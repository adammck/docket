package store

import (
	"context"
	"testing"
	"time"
)

func TestSaveAndLoadSnapshot(t *testing.T) {
	s := NewMemoryDeltaStore()
	ctx := context.Background()

	err := s.SaveSnapshot(ctx, Snapshot{
		CommitSHA: "abc",
		IsFull:    true,
		BlobKey:   "snapshots/abc.jsonl.gz",
	})
	if err != nil {
		t.Fatal(err)
	}

	snap, err := s.LoadLatestSnapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if snap == nil || snap.CommitSHA != "abc" || !snap.IsFull {
		t.Fatalf("unexpected snapshot: %+v", snap)
	}
}

func TestLoadLatestSnapshotNone(t *testing.T) {
	s := NewMemoryDeltaStore()
	snap, err := s.LoadLatestSnapshot(context.Background())
	if err != nil || snap != nil {
		t.Fatalf("expected nil, got %+v, %v", snap, err)
	}
}

func TestLoadLatestSnapshotSkipsDelta(t *testing.T) {
	s := NewMemoryDeltaStore()
	ctx := context.Background()

	s.SaveDelta(ctx, "d1", "abc", nil, nil)
	s.SaveSnapshot(ctx, Snapshot{CommitSHA: "full1", IsFull: true, BlobKey: "k"})
	s.SaveDelta(ctx, "d2", "full1", nil, nil)

	snap, _ := s.LoadLatestSnapshot(ctx)
	if snap.CommitSHA != "full1" {
		t.Fatalf("expected full1, got %s", snap.CommitSHA)
	}
}

func TestSaveAndLoadDelta(t *testing.T) {
	s := NewMemoryDeltaStore()
	ctx := context.Background()

	base := time.Now().Add(-time.Second)
	err := s.SaveDelta(ctx, "d1", "parent1", []DeltaEntry{
		{FilePath: "a.py", NodeID: "t1", Markers: 1},
	}, []DepPragma{
		{TestFile: "a.py", DepPrefix: "utils.py"},
	})
	if err != nil {
		t.Fatal(err)
	}

	deltas, err := s.LoadDeltasAfter(ctx, base)
	if err != nil {
		t.Fatal(err)
	}
	if len(deltas) != 1 {
		t.Fatalf("expected 1 delta, got %d", len(deltas))
	}
	if deltas[0].Snapshot.CommitSHA != "d1" {
		t.Fatal("wrong commit")
	}
	if len(deltas[0].Entries) != 1 || deltas[0].Entries[0].NodeID != "t1" {
		t.Fatal("wrong entries")
	}
	if len(deltas[0].Pragmas) != 1 {
		t.Fatal("wrong pragmas")
	}
}

func TestDeleteBefore(t *testing.T) {
	s := NewMemoryDeltaStore()
	ctx := context.Background()

	s.SaveDelta(ctx, "old", "p", nil, nil)
	time.Sleep(10 * time.Millisecond)
	cutoff := time.Now()
	time.Sleep(10 * time.Millisecond)
	s.SaveDelta(ctx, "new", "p", nil, nil)

	err := s.DeleteBefore(ctx, cutoff)
	if err != nil {
		t.Fatal(err)
	}

	deltas, _ := s.LoadDeltasAfter(ctx, time.Time{})
	if len(deltas) != 1 || deltas[0].Snapshot.CommitSHA != "new" {
		t.Fatalf("expected only 'new', got %+v", deltas)
	}
}

func TestSaveAndLoadMarkers(t *testing.T) {
	s := NewMemoryDeltaStore()
	ctx := context.Background()

	id, err := s.SaveMarker(ctx, "unit")
	if err != nil || id != 0 {
		t.Fatalf("expected 0, got %d, %v", id, err)
	}

	id2, _ := s.SaveMarker(ctx, "slow")
	if id2 != 1 {
		t.Fatalf("expected 1, got %d", id2)
	}

	// idempotent
	id3, _ := s.SaveMarker(ctx, "unit")
	if id3 != 0 {
		t.Fatalf("expected 0, got %d", id3)
	}

	names, err := s.LoadMarkers(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(names) != 2 || names[0] != "unit" || names[1] != "slow" {
		t.Fatalf("unexpected markers: %v", names)
	}
}

func TestMemoryDeltaStoreImplementsInterface(t *testing.T) {
	var _ DeltaStore = (*MemoryDeltaStore)(nil)
}
