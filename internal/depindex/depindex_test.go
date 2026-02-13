package depindex

import (
	"sort"
	"testing"
)

func TestAddAndLookupExactMatch(t *testing.T) {
	idx := New()
	idx.Add("tests/test_a.py", "lib/utils.py")

	got := idx.Lookup("lib/utils.py")
	if len(got) != 1 || got[0] != "tests/test_a.py" {
		t.Fatalf("expected [tests/test_a.py], got %v", got)
	}
}

func TestExactMatchDoesNotMatchPrefix(t *testing.T) {
	idx := New()
	idx.Add("tests/test_a.py", "lib/utils.py")

	got := idx.Lookup("lib/utils.py.bak")
	if len(got) != 0 {
		t.Fatalf("exact match should not match prefix, got %v", got)
	}
}

func TestDirectoryPrefixMatch(t *testing.T) {
	idx := New()
	idx.Add("tests/test_a.py", "lib/schemas/")

	got := idx.Lookup("lib/schemas/user.py")
	if len(got) != 1 || got[0] != "tests/test_a.py" {
		t.Fatalf("expected [tests/test_a.py], got %v", got)
	}

	got2 := idx.Lookup("lib/schemas/sub/nested.py")
	if len(got2) != 1 {
		t.Fatalf("dir prefix should match nested, got %v", got2)
	}
}

func TestDirectoryPrefixNoFalsePositive(t *testing.T) {
	idx := New()
	idx.Add("tests/test_a.py", "lib/schema/")

	got := idx.Lookup("lib/schemas/user.py")
	if len(got) != 0 {
		t.Fatalf("lib/schema/ should not match lib/schemas/user.py, got %v", got)
	}
}

func TestMultipleDepsForOneFile(t *testing.T) {
	idx := New()
	idx.Add("tests/test_a.py", "utils.py")
	idx.Add("tests/test_a.py", "config/")

	got := idx.Lookup("utils.py")
	if len(got) != 1 {
		t.Fatalf("expected 1, got %d", len(got))
	}
	got2 := idx.Lookup("config/settings.yaml")
	if len(got2) != 1 {
		t.Fatalf("expected 1, got %d", len(got2))
	}
}

func TestMultipleTestFilesForOneDep(t *testing.T) {
	idx := New()
	idx.Add("tests/test_a.py", "lib/models.py")
	idx.Add("tests/test_b.py", "lib/models.py")

	got := idx.Lookup("lib/models.py")
	sort.Strings(got)
	if len(got) != 2 || got[0] != "tests/test_a.py" || got[1] != "tests/test_b.py" {
		t.Fatalf("expected both test files, got %v", got)
	}
}

func TestRemove(t *testing.T) {
	idx := New()
	idx.Add("tests/test_a.py", "lib/x.py")
	idx.Add("tests/test_a.py", "lib/y.py")
	idx.Add("tests/test_b.py", "lib/x.py")

	idx.Remove("tests/test_a.py")

	got := idx.Lookup("lib/x.py")
	if len(got) != 1 || got[0] != "tests/test_b.py" {
		t.Fatalf("expected only test_b after remove, got %v", got)
	}

	got2 := idx.Lookup("lib/y.py")
	if len(got2) != 0 {
		t.Fatalf("expected empty after removing only dep holder, got %v", got2)
	}
}

func TestRemoveNonexistent(t *testing.T) {
	idx := New()
	idx.Remove("nonexistent.py") // should not panic
}

func TestLookupEmpty(t *testing.T) {
	idx := New()
	got := idx.Lookup("anything.py")
	if len(got) != 0 {
		t.Fatalf("expected empty, got %v", got)
	}
}
