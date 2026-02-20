package index

import (
	"bytes"
	"context"
	"fmt"
	"log"
	"path"
	"sync"
	"time"

	"golang.org/x/sync/errgroup"
	"golang.org/x/sync/singleflight"

	"github.com/adammck/docket/internal/blobstore"
	"github.com/adammck/docket/internal/classify"
	"github.com/adammck/docket/internal/collector"
	"github.com/adammck/docket/internal/depindex"
	"github.com/adammck/docket/internal/gitclient"
	"github.com/adammck/docket/internal/marker"
	"github.com/adammck/docket/internal/snapshot"
	"github.com/adammck/docket/internal/store"
	"github.com/adammck/docket/internal/trie"
	"github.com/adammck/docket/internal/types"
)

const maxAncestorWalk = 100

type RefIndex struct {
	CommitSHA   string
	ParentSHA   string
	Root        *trie.Node
	Timestamp   time.Time
	IsFull      bool
	LastQueried time.Time
}

type Index struct {
	mu         sync.RWMutex
	refs       map[string]*RefIndex
	depIdx     *depindex.Index
	markers    *marker.Registry
	coll       collector.Collector
	git        *gitclient.Client
	deltas     store.DeltaStore
	blobs      blobstore.BlobStore
	sflight    singleflight.Group
	maxWorkers int
}

func New(coll collector.Collector, git *gitclient.Client, deltas store.DeltaStore, blobs blobstore.BlobStore, markers *marker.Registry) *Index {
	return NewWithWorkers(coll, git, deltas, blobs, markers, 1)
}

func NewWithWorkers(coll collector.Collector, git *gitclient.Client, deltas store.DeltaStore, blobs blobstore.BlobStore, markers *marker.Registry, maxWorkers int) *Index {
	if maxWorkers < 1 {
		maxWorkers = 1
	}
	return &Index{
		refs:       make(map[string]*RefIndex),
		depIdx:     depindex.New(),
		markers:    markers,
		coll:       coll,
		git:        git,
		deltas:     deltas,
		blobs:      blobs,
		maxWorkers: maxWorkers,
	}
}

func (idx *Index) IsIndexed(sha string) bool {
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	_, ok := idx.refs[sha]
	return ok
}

func (idx *Index) IndexCommit(ctx context.Context, sha string, forceFull bool) error {
	_, err, _ := idx.sflight.Do(sha, func() (interface{}, error) {
		return nil, idx.indexCommitInner(ctx, sha, forceFull)
	})
	return err
}

func (idx *Index) indexCommitInner(ctx context.Context, sha string, forceFull bool) error {
	if idx.IsIndexed(sha) {
		return nil
	}

	if forceFull {
		return idx.fullCollection(ctx, sha)
	}

	ancestor, err := idx.git.Ancestors(ctx, sha, maxAncestorWalk, idx.IsIndexed)
	if err != nil {
		return idx.fullCollection(ctx, sha)
	}

	return idx.deltaCollection(ctx, sha, ancestor)
}

// targetResult holds the collection output for a single invalidation target.
type targetResult struct {
	target    classify.InvalidationTarget
	collected []types.CollectedFile
}

func (idx *Index) deltaCollection(ctx context.Context, sha, ancestor string) error {
	diffs, err := idx.git.Diff(ctx, ancestor, sha)
	if err != nil {
		return fmt.Errorf("diff %s..%s: %w", ancestor, sha, err)
	}

	result := classify.Classify(diffs, idx.coll, idx.depIdx)
	if result.ForceFull {
		return idx.fullCollection(ctx, sha)
	}

	// checkout so the working tree matches the commit being indexed
	if err := idx.git.Checkout(ctx, sha); err != nil {
		return fmt.Errorf("checkout %s: %w", sha, err)
	}

	idx.mu.RLock()
	ancestorRef := idx.refs[ancestor]
	idx.mu.RUnlock()
	if ancestorRef == nil {
		return fmt.Errorf("ancestor %s not found in refs", ancestor)
	}

	root := ancestorRef.Root

	// Collect invalidated targets in parallel using a bounded worker pool.
	// Each target is independent (read-only on the working tree), so the
	// collection subprocess can run concurrently. Results are stored by
	// index to preserve ordering and avoid locks on the results slice.
	results := make([]targetResult, len(result.Targets))

	g, gctx := errgroup.WithContext(ctx)
	g.SetLimit(idx.maxWorkers)

	for i, target := range result.Targets {
		results[i].target = target
		g.Go(func() error {
			collected, err := idx.coll.Collect(gctx, []string{target.Path})
			if err != nil {
				return fmt.Errorf("collect %s: %w", target.Path, err)
			}
			results[i].collected = collected
			return nil
		})
	}

	if err := g.Wait(); err != nil {
		return err
	}

	// Apply results to the trie sequentially (trie is immutable/structural-sharing,
	// so each Insert returns a new root that must feed the next operation).
	var deltaEntries []store.DeltaEntry
	var depPragmas []store.DepPragma

	for _, res := range results {
		for _, cf := range res.collected {
			for _, te := range cf.Tests {
				deltaEntries = append(deltaEntries, store.DeltaEntry{
					FilePath: cf.FilePath,
					NodeID:   te.NodeID,
					Markers:  int64(te.Markers),
				})
			}
			root = root.Insert(cf.FilePath, cf.Tests)

			// update dep index
			idx.depIdx.Remove(cf.FilePath)
			for _, dp := range cf.DepPragmas {
				idx.depIdx.Add(cf.FilePath, dp)
				depPragmas = append(depPragmas, store.DepPragma{
					TestFile:  cf.FilePath,
					DepPrefix: dp,
				})
			}
		}

		// handle dir target with no collected files — files may have been removed
		if res.target.Kind == classify.TargetDir && len(res.collected) == 0 {
			subtree := root.CollectSubtree(res.target.Path)
			for _, f := range subtree {
				root = root.Delete(f.FilePath)
				deltaEntries = append(deltaEntries, store.DeltaEntry{
					FilePath: f.FilePath, NodeID: "", Markers: 0,
				})
			}
		}
	}

	// process deletes
	for _, d := range result.Deletes {
		root = root.Delete(d)
		idx.depIdx.Remove(d)
		deltaEntries = append(deltaEntries, store.DeltaEntry{
			FilePath: d, NodeID: "", Markers: 0,
		})
	}

	// persist
	if err := idx.deltas.SaveDelta(ctx, sha, ancestor, deltaEntries, depPragmas); err != nil {
		return fmt.Errorf("save delta: %w", err)
	}

	idx.mu.Lock()
	idx.refs[sha] = &RefIndex{
		CommitSHA:   sha,
		ParentSHA:   ancestor,
		Root:        root,
		Timestamp:   time.Now(),
		IsFull:      false,
		LastQueried: time.Now(),
	}
	idx.mu.Unlock()

	return nil
}

func (idx *Index) fullCollection(ctx context.Context, sha string) error {
	// checkout so the working tree matches the commit being indexed
	if err := idx.git.Checkout(ctx, sha); err != nil {
		return fmt.Errorf("checkout %s: %w", sha, err)
	}

	files, err := idx.git.ListFiles(ctx, sha)
	if err != nil {
		return fmt.Errorf("list files: %w", err)
	}

	// deduplicate to directories containing test files
	targetSet := make(map[string]struct{})
	for _, f := range files {
		cls := idx.coll.ClassifyFile(f)
		if cls == types.Test {
			targetSet[path.Dir(f)] = struct{}{}
		}
	}

	targets := make([]string, 0, len(targetSet))
	for dir := range targetSet {
		targets = append(targets, dir)
	}

	collected, err := idx.coll.Collect(ctx, targets)
	if err != nil {
		return fmt.Errorf("full collect: %w", err)
	}

	root := trie.New()
	var snapFiles []snapshot.FileEntry
	var snapPragmas []snapshot.PragmaEntry

	for _, cf := range collected {
		root = root.Insert(cf.FilePath, cf.Tests)
		snapFiles = append(snapFiles, snapshot.FileEntry{
			FilePath: cf.FilePath,
			Tests:    cf.Tests,
		})

		idx.depIdx.Remove(cf.FilePath)
		for _, dp := range cf.DepPragmas {
			idx.depIdx.Add(cf.FilePath, dp)
			snapPragmas = append(snapPragmas, snapshot.PragmaEntry{
				TestFile:  cf.FilePath,
				DepPrefix: dp,
			})
		}
	}

	// write snapshot blob
	var buf bytes.Buffer
	if err := snapshot.Write(&buf, snapshot.Header{
		Markers:   idx.markers.Names(),
		CommitSHA: sha,
		CreatedAt: time.Now(),
	}, snapFiles, snapPragmas); err != nil {
		return fmt.Errorf("write snapshot: %w", err)
	}

	blobKey := fmt.Sprintf("docket/snapshots/%s.jsonl.gz", sha)
	if err := idx.blobs.Put(ctx, blobKey, &buf); err != nil {
		return fmt.Errorf("put blob: %w", err)
	}

	if err := idx.deltas.SaveSnapshot(ctx, store.Snapshot{
		CommitSHA: sha,
		IsFull:    true,
		BlobKey:   blobKey,
		CreatedAt: time.Now(),
	}); err != nil {
		return fmt.Errorf("save snapshot: %w", err)
	}

	idx.mu.Lock()
	idx.refs[sha] = &RefIndex{
		CommitSHA:   sha,
		Root:        root,
		Timestamp:   time.Now(),
		IsFull:      true,
		LastQueried: time.Now(),
	}
	idx.mu.Unlock()

	return nil
}

// QueryTests returns test IDs for the given ref, optionally scoped to changes vs base_ref.
func (idx *Index) QueryTests(ctx context.Context, ref string, baseRef string, markerNames []string) ([]string, error) {
	if err := idx.IndexCommit(ctx, ref, false); err != nil {
		return nil, fmt.Errorf("index ref %s: %w", ref, err)
	}

	idx.mu.Lock()
	refIdx := idx.refs[ref]
	if refIdx != nil {
		refIdx.LastQueried = time.Now()
	}
	idx.mu.Unlock()

	if refIdx == nil {
		return nil, fmt.Errorf("ref %s not indexed", ref)
	}

	var mask uint64
	if len(markerNames) > 0 {
		mask = idx.markers.ToBitmask(markerNames)
	}

	if baseRef == "" {
		return idx.collectAll(refIdx.Root, mask), nil
	}

	if err := idx.IndexCommit(ctx, baseRef, false); err != nil {
		return nil, fmt.Errorf("index base_ref %s: %w", baseRef, err)
	}

	diffs, err := idx.git.Diff(ctx, baseRef, ref)
	if err != nil {
		return nil, fmt.Errorf("diff %s..%s: %w", baseRef, ref, err)
	}

	changedFiles := make([]string, 0, len(diffs))
	for _, d := range diffs {
		changedFiles = append(changedFiles, d.Path)
		if d.OldPath != "" {
			changedFiles = append(changedFiles, d.OldPath)
		}
	}

	// map changed files to packages; use a simple heuristic: walk up until finding
	// a directory that contains test files in the trie
	pkgs := idx.findAffectedPackages(refIdx.Root, changedFiles)

	var results []string
	for _, pkg := range pkgs {
		var files []trie.FileResult
		if mask > 0 {
			// filter subtree
			allFiles := refIdx.Root.CollectSubtree(pkg)
			for _, f := range allFiles {
				var matched []types.TestEntry
				for _, te := range f.Tests {
					if te.Markers&mask != 0 {
						matched = append(matched, te)
					}
				}
				if len(matched) > 0 {
					files = append(files, trie.FileResult{FilePath: f.FilePath, Tests: matched})
				}
			}
		} else {
			files = refIdx.Root.CollectSubtree(pkg)
		}

		sep := idx.coll.Separator()
		for _, f := range files {
			for _, te := range f.Tests {
				results = append(results, f.FilePath+sep+te.NodeID)
			}
		}
	}

	return results, nil
}

func (idx *Index) collectAll(root *trie.Node, mask uint64) []string {
	var files []trie.FileResult
	if mask > 0 {
		files = root.CollectFiltered(mask)
	} else {
		files = root.Collect()
	}

	sep := idx.coll.Separator()
	var results []string
	for _, f := range files {
		for _, te := range f.Tests {
			results = append(results, f.FilePath+sep+te.NodeID)
		}
	}
	return results
}

func (idx *Index) findAffectedPackages(root *trie.Node, changedFiles []string) []string {
	allFiles := root.Collect()
	testDirs := make(map[string]struct{})
	for _, f := range allFiles {
		testDirs[path.Dir(f.FilePath)] = struct{}{}
	}

	seen := make(map[string]struct{})
	var pkgs []string
	for _, f := range changedFiles {
		dir := path.Dir(f)
		pkg := walkUpToTestDir(dir, testDirs)
		if pkg == "" {
			continue
		}
		if _, ok := seen[pkg]; ok {
			continue
		}
		seen[pkg] = struct{}{}
		pkgs = append(pkgs, pkg)
	}
	return pkgs
}

func walkUpToTestDir(dir string, testDirs map[string]struct{}) string {
	cur := dir
	for {
		if _, ok := testDirs[cur]; ok {
			return cur
		}
		// check if any test dir is under cur
		for td := range testDirs {
			if classify.HasPrefix(td, cur) {
				return cur
			}
		}
		parent := path.Dir(cur)
		if parent == cur || parent == "." {
			return ""
		}
		cur = parent
	}
}

// Restore rebuilds the in-memory trie from persisted state.
func (idx *Index) Restore(ctx context.Context) error {
	snap, err := idx.deltas.LoadLatestSnapshot(ctx)
	if err != nil {
		return fmt.Errorf("load latest snapshot: %w", err)
	}
	if snap == nil {
		log.Println("no snapshot found, starting fresh")
		return nil
	}

	// load blob
	rc, err := idx.blobs.Get(ctx, snap.BlobKey)
	if err != nil {
		return fmt.Errorf("get blob %s: %w", snap.BlobKey, err)
	}
	defer rc.Close()

	h, files, pragmas, err := snapshot.Read(rc)
	if err != nil {
		return fmt.Errorf("read snapshot: %w", err)
	}

	idx.markers.RestoreFrom(h.Markers)

	root := trie.New()
	for _, f := range files {
		root = root.Insert(f.FilePath, f.Tests)
	}
	for _, p := range pragmas {
		idx.depIdx.Add(p.TestFile, p.DepPrefix)
	}

	idx.mu.Lock()
	idx.refs[snap.CommitSHA] = &RefIndex{
		CommitSHA:   snap.CommitSHA,
		Root:        root,
		Timestamp:   snap.CreatedAt,
		IsFull:      true,
		LastQueried: time.Now(),
	}
	idx.mu.Unlock()

	// replay deltas
	deltas, err := idx.deltas.LoadDeltasAfter(ctx, snap.CreatedAt)
	if err != nil {
		return fmt.Errorf("load deltas: %w", err)
	}

	for _, d := range deltas {
		parentRef := idx.refs[d.Snapshot.ParentSHA]
		if parentRef == nil {
			continue
		}
		r := parentRef.Root
		fileEntries := make(map[string][]types.TestEntry)
		for _, e := range d.Entries {
			if e.NodeID == "" && e.Markers == 0 {
				r = r.Delete(e.FilePath)
			} else {
				fileEntries[e.FilePath] = append(fileEntries[e.FilePath], types.TestEntry{
					NodeID:  e.NodeID,
					Markers: uint64(e.Markers),
				})
			}
		}
		for fp, entries := range fileEntries {
			r = r.Insert(fp, entries)
		}
		for _, p := range d.Pragmas {
			idx.depIdx.Add(p.TestFile, p.DepPrefix)
		}
		idx.mu.Lock()
		idx.refs[d.Snapshot.CommitSHA] = &RefIndex{
			CommitSHA:   d.Snapshot.CommitSHA,
			ParentSHA:   d.Snapshot.ParentSHA,
			Root:        r,
			Timestamp:   d.Snapshot.CreatedAt,
			IsFull:      false,
			LastQueried: time.Now(),
		}
		idx.mu.Unlock()
	}

	return nil
}

// Compact creates a new full snapshot from the current state of the given ref.
func (idx *Index) Compact(ctx context.Context, sha string) error {
	idx.mu.RLock()
	ref := idx.refs[sha]
	idx.mu.RUnlock()
	if ref == nil {
		return fmt.Errorf("ref %s not indexed", sha)
	}

	files := ref.Root.Collect()
	var snapFiles []snapshot.FileEntry
	for _, f := range files {
		snapFiles = append(snapFiles, snapshot.FileEntry{
			FilePath: f.FilePath,
			Tests:    f.Tests,
		})
	}

	var buf bytes.Buffer
	if err := snapshot.Write(&buf, snapshot.Header{
		Markers:   idx.markers.Names(),
		CommitSHA: sha,
		CreatedAt: time.Now(),
	}, snapFiles, nil); err != nil {
		return fmt.Errorf("write snapshot: %w", err)
	}

	blobKey := fmt.Sprintf("docket/snapshots/%s.jsonl.gz", sha)
	if err := idx.blobs.Put(ctx, blobKey, &buf); err != nil {
		return fmt.Errorf("put blob: %w", err)
	}

	return idx.deltas.SaveSnapshot(ctx, store.Snapshot{
		CommitSHA: sha,
		IsFull:    true,
		BlobKey:   blobKey,
		CreatedAt: time.Now(),
	})
}

// EvictStale removes refs that haven't been queried within the given TTL.
func (idx *Index) EvictStale(ttl time.Duration, mainRef string) int {
	idx.mu.Lock()
	defer idx.mu.Unlock()

	cutoff := time.Now().Add(-ttl)
	evicted := 0
	for sha, ref := range idx.refs {
		if sha == mainRef {
			continue
		}
		if ref.LastQueried.Before(cutoff) {
			delete(idx.refs, sha)
			evicted++
		}
	}
	return evicted
}

// RefCount returns the number of indexed refs.
func (idx *Index) RefCount() int {
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	return len(idx.refs)
}

