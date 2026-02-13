package trie

import (
	"sort"
	"testing"

	"github.com/adammck/docket/internal/types"
)

func TestNewIsEmpty(t *testing.T) {
	r := New()
	if r == nil {
		t.Fatal("New returned nil")
	}
	got := r.Collect()
	if len(got) != 0 {
		t.Fatalf("expected empty, got %d entries", len(got))
	}
}

func TestInsertAndLookup(t *testing.T) {
	r := New()
	entries := []types.TestEntry{
		{NodeID: "test_one", Markers: 1},
		{NodeID: "test_two", Markers: 2},
	}
	r2 := r.Insert("pkg/foo/test_bar.py", entries)

	// original unchanged
	if got := r.Lookup("pkg/foo/test_bar.py"); got != nil {
		t.Fatal("original trie mutated")
	}

	// new trie has the entries
	got := r2.Lookup("pkg/foo/test_bar.py")
	if len(got) != 2 {
		t.Fatalf("expected 2 entries, got %d", len(got))
	}
	if got[0].NodeID != "test_one" || got[1].NodeID != "test_two" {
		t.Fatalf("unexpected entries: %+v", got)
	}
}

func TestInsertOverwrite(t *testing.T) {
	r := New()
	r = r.Insert("a/b.py", []types.TestEntry{{NodeID: "old", Markers: 0}})
	r = r.Insert("a/b.py", []types.TestEntry{{NodeID: "new", Markers: 1}})

	got := r.Lookup("a/b.py")
	if len(got) != 1 || got[0].NodeID != "new" {
		t.Fatalf("overwrite failed: %+v", got)
	}
}

func TestDelete(t *testing.T) {
	r := New()
	r = r.Insert("a/b.py", []types.TestEntry{{NodeID: "x"}})
	r2 := r.Delete("a/b.py")

	// original still has it
	if r.Lookup("a/b.py") == nil {
		t.Fatal("original mutated by delete")
	}

	// deleted version does not
	if r2.Lookup("a/b.py") != nil {
		t.Fatal("delete did not remove entry")
	}
}

func TestDeleteNonexistent(t *testing.T) {
	r := New()
	r2 := r.Delete("does/not/exist.py")
	if r2 != r {
		t.Fatal("delete of nonexistent path should return same root")
	}
}

func TestCollect(t *testing.T) {
	r := New()
	r = r.Insert("a/b/c.py", []types.TestEntry{{NodeID: "t1"}})
	r = r.Insert("a/b/d.py", []types.TestEntry{{NodeID: "t2"}})
	r = r.Insert("a/e.py", []types.TestEntry{{NodeID: "t3"}})
	r = r.Insert("f.py", []types.TestEntry{{NodeID: "t4"}})

	got := r.Collect()
	sort.Slice(got, func(i, j int) bool { return got[i].FilePath < got[j].FilePath })

	if len(got) != 4 {
		t.Fatalf("expected 4 files, got %d", len(got))
	}

	expected := []string{"a/b/c.py", "a/b/d.py", "a/e.py", "f.py"}
	for i, e := range expected {
		if got[i].FilePath != e {
			t.Errorf("got[%d].FilePath = %q, want %q", i, got[i].FilePath, e)
		}
	}
}

func TestCollectSubtree(t *testing.T) {
	r := New()
	r = r.Insert("pkg/foo/test_a.py", []types.TestEntry{{NodeID: "t1"}})
	r = r.Insert("pkg/foo/sub/test_b.py", []types.TestEntry{{NodeID: "t2"}})
	r = r.Insert("pkg/bar/test_c.py", []types.TestEntry{{NodeID: "t3"}})

	got := r.CollectSubtree("pkg/foo")
	sort.Slice(got, func(i, j int) bool { return got[i].FilePath < got[j].FilePath })

	if len(got) != 2 {
		t.Fatalf("expected 2 files, got %d", len(got))
	}
	if got[0].FilePath != "pkg/foo/sub/test_b.py" || got[1].FilePath != "pkg/foo/test_a.py" {
		t.Fatalf("unexpected: %+v", got)
	}
}

func TestCollectSubtreeRoot(t *testing.T) {
	r := New()
	r = r.Insert("a.py", []types.TestEntry{{NodeID: "t1"}})
	r = r.Insert("b/c.py", []types.TestEntry{{NodeID: "t2"}})

	got := r.CollectSubtree("")
	if len(got) != 2 {
		t.Fatalf("expected 2 files from root subtree, got %d", len(got))
	}
}

func TestCollectFiltered(t *testing.T) {
	r := New()
	r = r.Insert("a.py", []types.TestEntry{
		{NodeID: "t1", Markers: 0b01},
		{NodeID: "t2", Markers: 0b10},
		{NodeID: "t3", Markers: 0b11},
	})

	got := r.CollectFiltered(0b01)
	if len(got) != 1 || len(got[0].Tests) != 2 {
		t.Fatalf("expected 1 file with 2 matching tests, got %+v", got)
	}
	ids := []string{got[0].Tests[0].NodeID, got[0].Tests[1].NodeID}
	sort.Strings(ids)
	if ids[0] != "t1" || ids[1] != "t3" {
		t.Fatalf("unexpected filtered tests: %v", ids)
	}
}

func TestCollectFilteredEmpty(t *testing.T) {
	r := New()
	r = r.Insert("a.py", []types.TestEntry{
		{NodeID: "t1", Markers: 0b01},
	})

	got := r.CollectFiltered(0b10)
	if len(got) != 0 {
		t.Fatalf("expected 0 files, got %d", len(got))
	}
}

func TestStructuralSharing(t *testing.T) {
	r := New()
	r = r.Insert("a/x.py", []types.TestEntry{{NodeID: "t1"}})
	r = r.Insert("b/y.py", []types.TestEntry{{NodeID: "t2"}})

	// modify only under a/
	r2 := r.Insert("a/z.py", []types.TestEntry{{NodeID: "t3"}})

	// b/ subtree should be shared (same pointer)
	bNode := findChild(r, "b")
	bNode2 := findChild(r2, "b")
	if bNode != bNode2 {
		t.Fatal("subtree b/ was not structurally shared")
	}

	// a/ subtree should differ
	aNode := findChild(r, "a")
	aNode2 := findChild(r2, "a")
	if aNode == aNode2 {
		t.Fatal("subtree a/ should differ after insert under a/")
	}
}

func TestStructuralSharingOnDelete(t *testing.T) {
	r := New()
	r = r.Insert("a/x.py", []types.TestEntry{{NodeID: "t1"}})
	r = r.Insert("b/y.py", []types.TestEntry{{NodeID: "t2"}})

	r2 := r.Delete("a/x.py")

	bNode := findChild(r, "b")
	bNode2 := findChild(r2, "b")
	if bNode != bNode2 {
		t.Fatal("subtree b/ was not structurally shared after delete")
	}
}

func TestDeletePrunesEmptyNodes(t *testing.T) {
	r := New()
	r = r.Insert("a/b/c.py", []types.TestEntry{{NodeID: "t1"}})
	r = r.Delete("a/b/c.py")

	// after deleting the only leaf, intermediate nodes should be pruned
	if findChild(r, "a") != nil {
		t.Fatal("expected intermediate node 'a' to be pruned")
	}
}

func TestMultipleFilesInSameDir(t *testing.T) {
	r := New()
	r = r.Insert("d/a.py", []types.TestEntry{{NodeID: "t1"}})
	r = r.Insert("d/b.py", []types.TestEntry{{NodeID: "t2"}})

	got := r.CollectSubtree("d")
	if len(got) != 2 {
		t.Fatalf("expected 2, got %d", len(got))
	}
}

func TestInsertEmptyEntries(t *testing.T) {
	r := New()
	r = r.Insert("a.py", nil)
	got := r.Lookup("a.py")
	if got != nil {
		t.Fatal("inserting nil entries should not create a leaf")
	}
}

func TestCollectSubtreeNonexistent(t *testing.T) {
	r := New()
	r = r.Insert("a/b.py", []types.TestEntry{{NodeID: "t1"}})
	got := r.CollectSubtree("nonexistent")
	if len(got) != 0 {
		t.Fatalf("expected 0, got %d", len(got))
	}
}

func TestDeleteFromDirWithMultipleFiles(t *testing.T) {
	r := New()
	r = r.Insert("d/a.py", []types.TestEntry{{NodeID: "t1"}})
	r = r.Insert("d/b.py", []types.TestEntry{{NodeID: "t2"}})

	r2 := r.Delete("d/a.py")
	if r2.Lookup("d/a.py") != nil {
		t.Fatal("a.py should be deleted")
	}
	if r2.Lookup("d/b.py") == nil {
		t.Fatal("b.py should still exist")
	}
}

func TestDeleteDeepPreservesShallowLeaf(t *testing.T) {
	// dir node "a" has entries and children
	r := New()
	r = r.Insert("a", []types.TestEntry{{NodeID: "t_at_a"}})
	r = r.Insert("a/b.py", []types.TestEntry{{NodeID: "t1"}})

	r2 := r.Delete("a/b.py")
	if r2.Lookup("a") == nil {
		t.Fatal("leaf at 'a' should still exist")
	}
	if r2.Lookup("a/b.py") != nil {
		t.Fatal("a/b.py should be deleted")
	}
}

func TestDeleteLeafKeepingChildren(t *testing.T) {
	r := New()
	r = r.Insert("a/b", []types.TestEntry{{NodeID: "at_b"}})
	r = r.Insert("a/b/c.py", []types.TestEntry{{NodeID: "t1"}})

	r2 := r.Delete("a/b")
	if r2.Lookup("a/b") != nil {
		t.Fatal("leaf at a/b should be gone")
	}
	if r2.Lookup("a/b/c.py") == nil {
		t.Fatal("a/b/c.py should still exist")
	}
}

func findChild(n *Node, seg string) *Node {
	for _, c := range n.children {
		if c.segment == seg {
			return c
		}
	}
	return nil
}
