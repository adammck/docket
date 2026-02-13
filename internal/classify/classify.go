package classify

import (
	"path"
	"strings"

	"github.com/adammck/docket/internal/collector"
	"github.com/adammck/docket/internal/depindex"
	"github.com/adammck/docket/internal/types"
)

type DiffEntry struct {
	Status string // A, M, D, R
	Path   string
	// OldPath is set when Status is R (rename).
	OldPath string
}

type TargetKind int

const (
	TargetFile TargetKind = iota
	TargetDir
)

type InvalidationTarget struct {
	Path string
	Kind TargetKind
}

type Result struct {
	Targets   []InvalidationTarget
	Deletes   []string // file paths to remove from trie
	ForceFull bool
}

// Classify takes a set of diff entries and determines what needs re-collection.
func Classify(diffs []DiffEntry, coll collector.Collector, depIdx *depindex.Index) Result {
	var targets []InvalidationTarget
	var deletes []string
	dirTargets := make(map[string]struct{})
	fileTargets := make(map[string]struct{})

	for _, d := range diffs {
		entries := []struct {
			path   string
			status string
		}{{d.Path, d.Status}}

		if d.Status == "R" {
			entries = []struct {
				path   string
				status string
			}{
				{d.OldPath, "D"},
				{d.Path, "A"},
			}
		}

		for _, e := range entries {
			if e.status == "D" {
				cls := coll.ClassifyFile(e.path)
				switch cls {
				case types.Test:
					deletes = append(deletes, e.path)
				case types.Conftest:
					dir := path.Dir(e.path)
					if dir == "." {
						return Result{ForceFull: true}
					}
					dirTargets[dir] = struct{}{}
				case types.Config:
					dir := path.Dir(e.path)
					dirTargets[dir] = struct{}{}
				default:
					for _, tf := range depIdx.Lookup(e.path) {
						fileTargets[tf] = struct{}{}
					}
				}
				continue
			}

			cls := coll.ClassifyFile(e.path)
			switch cls {
			case types.Test:
				fileTargets[e.path] = struct{}{}
			case types.Config:
				dir := path.Dir(e.path)
				dirTargets[dir] = struct{}{}
			case types.Conftest:
				dir := path.Dir(e.path)
				if dir == "." {
					return Result{ForceFull: true}
				}
				dirTargets[dir] = struct{}{}
			default:
				for _, tf := range depIdx.Lookup(e.path) {
					fileTargets[tf] = struct{}{}
				}
			}
		}
	}

	// dedup: dir invalidation subsumes file invalidation within it
	for f := range fileTargets {
		if isSubsumed(f, dirTargets) {
			delete(fileTargets, f)
		}
	}

	for dir := range dirTargets {
		targets = append(targets, InvalidationTarget{Path: dir, Kind: TargetDir})
	}
	for f := range fileTargets {
		targets = append(targets, InvalidationTarget{Path: f, Kind: TargetFile})
	}

	return Result{Targets: targets, Deletes: deletes}
}

func isSubsumed(filePath string, dirs map[string]struct{}) bool {
	dir := filePath
	for {
		dir = path.Dir(dir)
		if dir == "." || dir == "/" {
			return false
		}
		if _, ok := dirs[dir]; ok {
			return true
		}
	}
}

// DeduplicateDeletes removes delete entries that are under a dir invalidation target.
func DeduplicateDeletes(deletes []string, dirTargets map[string]struct{}) []string {
	var result []string
	for _, d := range deletes {
		if !isSubsumed(d, dirTargets) {
			result = append(result, d)
		}
	}
	return result
}

// DirsFromPaths extracts the directory portion for path → package mapping at query time.
func DirsFromPaths(paths []string) []string {
	seen := make(map[string]struct{})
	var result []string
	for _, p := range paths {
		d := path.Dir(p)
		if _, ok := seen[d]; ok {
			continue
		}
		seen[d] = struct{}{}
		result = append(result, d)
	}
	return result
}

// PackageDirs walks up from each changed file to find package roots.
func PackageDirs(changedFiles []string, isPackageRoot func(string) bool) []string {
	seen := make(map[string]struct{})
	var result []string
	for _, f := range changedFiles {
		dir := path.Dir(f)
		pkg := findPackageRoot(dir, isPackageRoot)
		if _, ok := seen[pkg]; ok {
			continue
		}
		seen[pkg] = struct{}{}
		result = append(result, pkg)
	}
	return result
}

func findPackageRoot(dir string, isPackageRoot func(string) bool) string {
	cur := dir
	for {
		if isPackageRoot(cur) {
			return cur
		}
		parent := path.Dir(cur)
		if parent == cur || parent == "." || parent == "/" {
			return cur
		}
		cur = parent
	}
}

// HasPrefix checks if changedPath is under dirPath.
func HasPrefix(changedPath, dirPath string) bool {
	return strings.HasPrefix(changedPath, dirPath+"/") || changedPath == dirPath
}
