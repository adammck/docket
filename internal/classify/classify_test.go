package classify

import (
	"sort"
	"testing"

	"github.com/adammck/docket/internal/collector"
	"github.com/adammck/docket/internal/depindex"
	"github.com/adammck/docket/internal/types"
)

func newColl() *collector.StubCollector {
	return &collector.StubCollector{
		Classification: map[string]types.FileClass{
			"pkg/foo/test_a.py":    types.Test,
			"pkg/foo/test_b.py":    types.Test,
			"pkg/bar/test_c.py":    types.Test,
			"pkg/foo/conftest.py":  types.Conftest,
			"conftest.py":          types.Conftest,
			"pkg/foo/pyproject.toml": types.Config,
		},
	}
}

func TestClassifyTestFile(t *testing.T) {
	r := Classify([]DiffEntry{
		{Status: "M", Path: "pkg/foo/test_a.py"},
	}, newColl(), depindex.New())

	if r.ForceFull {
		t.Fatal("should not force full")
	}
	if len(r.Targets) != 1 || r.Targets[0].Path != "pkg/foo/test_a.py" || r.Targets[0].Kind != TargetFile {
		t.Fatalf("unexpected: %+v", r.Targets)
	}
}

func TestClassifyConfig(t *testing.T) {
	r := Classify([]DiffEntry{
		{Status: "M", Path: "pkg/foo/pyproject.toml"},
	}, newColl(), depindex.New())

	if len(r.Targets) != 1 || r.Targets[0].Path != "pkg/foo" || r.Targets[0].Kind != TargetDir {
		t.Fatalf("config should invalidate dir: %+v", r.Targets)
	}
}

func TestClassifyConftest(t *testing.T) {
	r := Classify([]DiffEntry{
		{Status: "M", Path: "pkg/foo/conftest.py"},
	}, newColl(), depindex.New())

	if len(r.Targets) != 1 || r.Targets[0].Path != "pkg/foo" || r.Targets[0].Kind != TargetDir {
		t.Fatalf("conftest should invalidate dir: %+v", r.Targets)
	}
}

func TestClassifyRootConftest(t *testing.T) {
	r := Classify([]DiffEntry{
		{Status: "M", Path: "conftest.py"},
	}, newColl(), depindex.New())

	if !r.ForceFull {
		t.Fatal("root conftest should force full")
	}
}

func TestClassifyIgnoreWithDepPragma(t *testing.T) {
	idx := depindex.New()
	idx.Add("pkg/foo/test_a.py", "pkg/foo/utils.py")

	r := Classify([]DiffEntry{
		{Status: "M", Path: "pkg/foo/utils.py"},
	}, newColl(), idx)

	if len(r.Targets) != 1 || r.Targets[0].Path != "pkg/foo/test_a.py" {
		t.Fatalf("dep pragma should invalidate test file: %+v", r.Targets)
	}
}

func TestClassifyIgnoreWithoutDepPragma(t *testing.T) {
	r := Classify([]DiffEntry{
		{Status: "M", Path: "pkg/foo/utils.py"},
	}, newColl(), depindex.New())

	if len(r.Targets) != 0 {
		t.Fatalf("no dep pragma, should skip: %+v", r.Targets)
	}
}

func TestClassifyDeletedTestFile(t *testing.T) {
	r := Classify([]DiffEntry{
		{Status: "D", Path: "pkg/foo/test_a.py"},
	}, newColl(), depindex.New())

	if len(r.Deletes) != 1 || r.Deletes[0] != "pkg/foo/test_a.py" {
		t.Fatalf("expected delete, got: %+v", r)
	}
	if len(r.Targets) != 0 {
		t.Fatalf("delete should not add targets: %+v", r.Targets)
	}
}

func TestClassifyRename(t *testing.T) {
	r := Classify([]DiffEntry{
		{Status: "R", Path: "pkg/foo/test_b.py", OldPath: "pkg/foo/test_a.py"},
	}, newColl(), depindex.New())

	if len(r.Deletes) != 1 || r.Deletes[0] != "pkg/foo/test_a.py" {
		t.Fatalf("rename should delete old: %+v", r.Deletes)
	}
	if len(r.Targets) != 1 || r.Targets[0].Path != "pkg/foo/test_b.py" {
		t.Fatalf("rename should add new: %+v", r.Targets)
	}
}

func TestClassifyDedup(t *testing.T) {
	r := Classify([]DiffEntry{
		{Status: "M", Path: "pkg/foo/conftest.py"},
		{Status: "M", Path: "pkg/foo/test_a.py"},
	}, newColl(), depindex.New())

	// conftest invalidates pkg/foo dir, which subsumes test_a.py
	if len(r.Targets) != 1 || r.Targets[0].Kind != TargetDir {
		t.Fatalf("file under dir target should be deduped: %+v", r.Targets)
	}
}

func TestClassifyDeletedConftest(t *testing.T) {
	r := Classify([]DiffEntry{
		{Status: "D", Path: "pkg/foo/conftest.py"},
	}, newColl(), depindex.New())

	if len(r.Targets) != 1 || r.Targets[0].Path != "pkg/foo" || r.Targets[0].Kind != TargetDir {
		t.Fatalf("deleted conftest should invalidate dir: %+v", r.Targets)
	}
}

func TestClassifyDeletedRootConftest(t *testing.T) {
	r := Classify([]DiffEntry{
		{Status: "D", Path: "conftest.py"},
	}, newColl(), depindex.New())

	if !r.ForceFull {
		t.Fatal("deleted root conftest should force full")
	}
}

func TestClassifyDeletedConfig(t *testing.T) {
	r := Classify([]DiffEntry{
		{Status: "D", Path: "pkg/foo/pyproject.toml"},
	}, newColl(), depindex.New())

	if len(r.Targets) != 1 || r.Targets[0].Path != "pkg/foo" || r.Targets[0].Kind != TargetDir {
		t.Fatalf("deleted config should invalidate dir: %+v", r.Targets)
	}
}

func TestClassifyDeletedIgnoredWithDep(t *testing.T) {
	idx := depindex.New()
	idx.Add("tests/test_a.py", "lib/utils.py")

	r := Classify([]DiffEntry{
		{Status: "D", Path: "lib/utils.py"},
	}, newColl(), idx)

	if len(r.Targets) != 1 || r.Targets[0].Path != "tests/test_a.py" {
		t.Fatalf("deleted dep should invalidate test: %+v", r.Targets)
	}
}

func TestPackageDirs(t *testing.T) {
	isRoot := func(dir string) bool {
		return dir == "pkg/foo" || dir == "pkg/bar"
	}

	dirs := PackageDirs([]string{
		"pkg/foo/tests/test_a.py",
		"pkg/foo/utils.py",
		"pkg/bar/tests/test_b.py",
	}, isRoot)

	sort.Strings(dirs)
	if len(dirs) != 2 || dirs[0] != "pkg/bar" || dirs[1] != "pkg/foo" {
		t.Fatalf("unexpected: %v", dirs)
	}
}

func TestPackageDirsFallsToRoot(t *testing.T) {
	isRoot := func(dir string) bool { return false }
	dirs := PackageDirs([]string{"tests/test_a.py"}, isRoot)
	if len(dirs) != 1 || dirs[0] != "tests" {
		t.Fatalf("should fall back to deepest dir: %v", dirs)
	}
}

func TestHasPrefix(t *testing.T) {
	if !HasPrefix("pkg/foo/bar.py", "pkg/foo") {
		t.Fatal("should match")
	}
	if !HasPrefix("pkg/foo", "pkg/foo") {
		t.Fatal("exact match should work")
	}
	if HasPrefix("pkg/foobar/x.py", "pkg/foo") {
		t.Fatal("should not match partial dir name")
	}
}
