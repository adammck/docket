package index

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/adammck/docket/internal/blobstore"
	"github.com/adammck/docket/internal/collector"
	"github.com/adammck/docket/internal/gitclient"
	"github.com/adammck/docket/internal/marker"
	"github.com/adammck/docket/internal/store"
	"github.com/adammck/docket/internal/types"
)

type testEnv struct {
	idx      *Index
	cloneDir string
	workDir  string
	commits  []string // in order
	coll     *collector.StubCollector
	deltas   *store.MemoryDeltaStore
	blobs    *blobstore.MemoryBlobStore
}

func setup(t *testing.T) *testEnv {
	t.Helper()
	workDir := t.TempDir()
	cloneDir := t.TempDir()

	gitEnv := append(os.Environ(),
		"GIT_AUTHOR_NAME=test",
		"GIT_AUTHOR_EMAIL=test@test.com",
		"GIT_COMMITTER_NAME=test",
		"GIT_COMMITTER_EMAIL=test@test.com",
		"GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_CONFIG_SYSTEM=/dev/null",
	)

	run := func(dir string, args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = gitEnv
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %s: %v", args, out, err)
		}
		return string(out)
	}

	write := func(name, content string) {
		t.Helper()
		p := filepath.Join(workDir, name)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(content), 0o644)
	}

	getSHA := func(dir, ref string) string {
		cmd := exec.Command("git", "-C", dir, "rev-parse", ref)
		out, _ := cmd.Output()
		return string(out[:40])
	}

	// commit 1: initial
	run(workDir, "init", "-b", "main")
	write("pkg/foo/test_a.py", "def test_one(): pass")
	write("pkg/foo/conftest.py", "# conftest")
	write("pkg/foo/pyproject.toml", "[tool.pytest]")
	run(workDir, "add", ".")
	run(workDir, "commit", "-m", "initial")
	c1 := getSHA(workDir, "HEAD")

	// commit 2: add test_b
	write("pkg/foo/test_b.py", "def test_two(): pass")
	run(workDir, "add", ".")
	run(workDir, "commit", "-m", "add test_b")
	c2 := getSHA(workDir, "HEAD")

	// commit 3: modify test_a, add test_c in new pkg
	write("pkg/foo/test_a.py", "def test_one_v2(): pass")
	write("pkg/bar/test_c.py", "def test_three(): pass")
	run(workDir, "add", ".")
	run(workDir, "commit", "-m", "modify and add")
	c3 := getSHA(workDir, "HEAD")

	// non-bare clone (checkout needs working tree)
	os.RemoveAll(cloneDir)
	cmd := exec.Command("git", "clone", workDir, cloneDir)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("clone: %s: %v", out, err)
	}

	coll := &collector.StubCollector{
		Classification: map[string]types.FileClass{
			"pkg/foo/test_a.py":      types.Test,
			"pkg/foo/test_b.py":      types.Test,
			"pkg/bar/test_c.py":      types.Test,
			"pkg/foo/conftest.py":    types.Conftest,
			"pkg/foo/pyproject.toml": types.Config,
		},
		Files: map[string][]types.CollectedFile{
			"pkg/foo/test_a.py": {
				{FilePath: "pkg/foo/test_a.py", Tests: []types.TestEntry{{NodeID: "test_one", Markers: 1}}},
			},
			"pkg/foo/test_b.py": {
				{FilePath: "pkg/foo/test_b.py", Tests: []types.TestEntry{{NodeID: "test_two", Markers: 2}}},
			},
			"pkg/bar/test_c.py": {
				{FilePath: "pkg/bar/test_c.py", Tests: []types.TestEntry{{NodeID: "test_three", Markers: 1}}},
			},
			"pkg/foo": {
				{FilePath: "pkg/foo/test_a.py", Tests: []types.TestEntry{{NodeID: "test_one", Markers: 1}}},
				{FilePath: "pkg/foo/test_b.py", Tests: []types.TestEntry{{NodeID: "test_two", Markers: 2}}},
			},
			"pkg/bar": {
				{FilePath: "pkg/bar/test_c.py", Tests: []types.TestEntry{{NodeID: "test_three", Markers: 1}}},
			},
		},
	}

	ds := store.NewMemoryDeltaStore()
	bs := blobstore.NewMemoryBlobStore()
	git := gitclient.New(cloneDir)
	markers := marker.New()

	idx := New(coll, git, ds, bs, markers)

	return &testEnv{
		idx:      idx,
		cloneDir: cloneDir,
		workDir:  workDir,
		commits: []string{c1, c2, c3},
		coll:    coll,
		deltas:  ds,
		blobs:   bs,
	}
}

func TestFullCollection(t *testing.T) {
	env := setup(t)
	ctx := context.Background()

	err := env.idx.IndexCommit(ctx, env.commits[0], true)
	if err != nil {
		t.Fatal(err)
	}
	if !env.idx.IsIndexed(env.commits[0]) {
		t.Fatal("should be indexed")
	}
	if env.idx.RefCount() != 1 {
		t.Fatalf("expected 1 ref, got %d", env.idx.RefCount())
	}
}

func TestDeltaCollection(t *testing.T) {
	env := setup(t)
	ctx := context.Background()

	// index first commit as full
	err := env.idx.IndexCommit(ctx, env.commits[0], true)
	if err != nil {
		t.Fatal(err)
	}

	// index second commit — should use delta
	err = env.idx.IndexCommit(ctx, env.commits[1], false)
	if err != nil {
		t.Fatal(err)
	}
	if env.idx.RefCount() != 2 {
		t.Fatalf("expected 2 refs, got %d", env.idx.RefCount())
	}
}

func TestQueryTestsAll(t *testing.T) {
	env := setup(t)
	ctx := context.Background()

	env.idx.IndexCommit(ctx, env.commits[2], true)

	tests, err := env.idx.QueryTests(ctx, env.commits[2], "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(tests) != 3 {
		t.Fatalf("expected 3 tests, got %d: %v", len(tests), tests)
	}
}

func TestQueryTestsWithBaseRef(t *testing.T) {
	env := setup(t)
	ctx := context.Background()

	env.idx.IndexCommit(ctx, env.commits[0], true)
	env.idx.IndexCommit(ctx, env.commits[2], true)

	tests, err := env.idx.QueryTests(ctx, env.commits[2], env.commits[0], nil)
	if err != nil {
		t.Fatal(err)
	}
	// changes between c0 and c2: test_b added, test_a modified, test_c added
	// affected packages: pkg/foo, pkg/bar
	if len(tests) < 2 {
		t.Fatalf("expected at least 2 tests, got %d: %v", len(tests), tests)
	}
}

func TestQueryTestsWithMarkers(t *testing.T) {
	env := setup(t)
	ctx := context.Background()

	env.idx.markers.Register("unit")   // bit 0
	env.idx.markers.Register("slow")   // bit 1

	env.idx.IndexCommit(ctx, env.commits[2], true)

	// marker filter: bit 1 (slow) — test_two has markers=2=0b10
	tests, err := env.idx.QueryTests(ctx, env.commits[2], "", []string{"slow"})
	if err != nil {
		t.Fatal(err)
	}
	if len(tests) != 1 {
		t.Fatalf("expected 1 test with 'slow' marker, got %d: %v", len(tests), tests)
	}
}

func TestQueryTestsLazyIndex(t *testing.T) {
	env := setup(t)
	ctx := context.Background()

	// query without pre-indexing — should trigger lazy index
	tests, err := env.idx.QueryTests(ctx, env.commits[0], "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(tests) == 0 {
		t.Fatal("expected tests from lazy index")
	}
	if !env.idx.IsIndexed(env.commits[0]) {
		t.Fatal("should be indexed after lazy query")
	}
}

func TestCompact(t *testing.T) {
	env := setup(t)
	ctx := context.Background()

	env.idx.IndexCommit(ctx, env.commits[0], true)
	err := env.idx.Compact(ctx, env.commits[0])
	if err != nil {
		t.Fatal(err)
	}
}

func TestCompactNotIndexed(t *testing.T) {
	env := setup(t)
	err := env.idx.Compact(context.Background(), "nonexistent")
	if err == nil {
		t.Fatal("expected error for non-indexed ref")
	}
}

func TestEvictStale(t *testing.T) {
	env := setup(t)
	ctx := context.Background()

	env.idx.IndexCommit(ctx, env.commits[0], true)
	env.idx.IndexCommit(ctx, env.commits[1], false)

	// artificially age both refs
	env.idx.mu.Lock()
	for _, ref := range env.idx.refs {
		ref.LastQueried = time.Now().Add(-2 * time.Hour)
	}
	env.idx.mu.Unlock()

	evicted := env.idx.EvictStale(1*time.Hour, env.commits[0])
	// commits[0] is "main", should be preserved
	if evicted != 1 {
		t.Fatalf("expected 1 evicted, got %d", evicted)
	}
	if env.idx.RefCount() != 1 {
		t.Fatalf("expected 1 ref remaining, got %d", env.idx.RefCount())
	}
}

func TestRestoreFromSnapshot(t *testing.T) {
	env := setup(t)
	ctx := context.Background()

	// index and compact
	env.idx.IndexCommit(ctx, env.commits[0], true)

	// create new index with same stores
	idx2 := New(env.coll, gitclient.New(env.cloneDir), env.deltas, env.blobs, marker.New())
	err := idx2.Restore(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !idx2.IsIndexed(env.commits[0]) {
		t.Fatal("restored index should have commit[0]")
	}

	tests, err := idx2.QueryTests(ctx, env.commits[0], "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(tests) == 0 {
		t.Fatal("restored index should return tests")
	}
}

func TestRestoreEmpty(t *testing.T) {
	ds := store.NewMemoryDeltaStore()
	bs := blobstore.NewMemoryBlobStore()
	idx := New(nil, nil, ds, bs, marker.New())

	err := idx.Restore(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if idx.RefCount() != 0 {
		t.Fatal("empty restore should have 0 refs")
	}
}

func setupWithWorkers(t *testing.T, workers int) *testEnv {
	t.Helper()
	env := setup(t)
	// rebuild the index with the specified worker count
	env.idx = NewWithWorkers(env.coll, gitclient.New(env.cloneDir), env.deltas, env.blobs, marker.New(), workers)
	return env
}

func TestDeltaCollectionParallel(t *testing.T) {
	env := setupWithWorkers(t, 4)
	ctx := context.Background()

	// index first commit as full
	err := env.idx.IndexCommit(ctx, env.commits[0], true)
	if err != nil {
		t.Fatal(err)
	}

	// index third commit (has changes in both pkg/foo and pkg/bar) — delta
	// collection should fan out to multiple workers
	err = env.idx.IndexCommit(ctx, env.commits[2], false)
	if err != nil {
		t.Fatal(err)
	}
	if env.idx.RefCount() != 2 {
		t.Fatalf("expected 2 refs, got %d", env.idx.RefCount())
	}

	// verify the indexed data is correct
	tests, err := env.idx.QueryTests(ctx, env.commits[2], "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(tests) != 3 {
		t.Fatalf("expected 3 tests, got %d: %v", len(tests), tests)
	}
}

func TestDeltaCollectionParallelSingleWorker(t *testing.T) {
	// with workers=1, behavior should be identical to sequential
	env := setupWithWorkers(t, 1)
	ctx := context.Background()

	err := env.idx.IndexCommit(ctx, env.commits[0], true)
	if err != nil {
		t.Fatal(err)
	}

	err = env.idx.IndexCommit(ctx, env.commits[2], false)
	if err != nil {
		t.Fatal(err)
	}

	tests, err := env.idx.QueryTests(ctx, env.commits[2], "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(tests) != 3 {
		t.Fatalf("expected 3 tests, got %d: %v", len(tests), tests)
	}
}

func TestNewWithWorkersDefaults(t *testing.T) {
	ds := store.NewMemoryDeltaStore()
	bs := blobstore.NewMemoryBlobStore()

	// 0 should be clamped to 1
	idx := NewWithWorkers(nil, nil, ds, bs, marker.New(), 0)
	if idx.maxWorkers != 1 {
		t.Fatalf("expected maxWorkers=1, got %d", idx.maxWorkers)
	}

	// negative should be clamped to 1
	idx = NewWithWorkers(nil, nil, ds, bs, marker.New(), -5)
	if idx.maxWorkers != 1 {
		t.Fatalf("expected maxWorkers=1, got %d", idx.maxWorkers)
	}

	// positive should be kept as-is
	idx = NewWithWorkers(nil, nil, ds, bs, marker.New(), 8)
	if idx.maxWorkers != 8 {
		t.Fatalf("expected maxWorkers=8, got %d", idx.maxWorkers)
	}
}

func TestIndexCommitIdempotent(t *testing.T) {
	env := setup(t)
	ctx := context.Background()

	env.idx.IndexCommit(ctx, env.commits[0], true)
	env.idx.IndexCommit(ctx, env.commits[0], true)
	if env.idx.RefCount() != 1 {
		t.Fatalf("expected 1 ref, got %d", env.idx.RefCount())
	}
}
