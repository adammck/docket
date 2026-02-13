//go:build postgres

package store

import (
	"context"
	"os"
	"testing"
	"time"
)

// Run with: go test -tags=postgres -run TestPostgres ./internal/store/
// Requires DOCKET_TEST_DSN env var (e.g. "postgres://localhost/docket_test?sslmode=disable")

func getTestDSN(t *testing.T) string {
	dsn := os.Getenv("DOCKET_TEST_DSN")
	if dsn == "" {
		t.Skip("DOCKET_TEST_DSN not set")
	}
	return dsn
}

func setupPG(t *testing.T) *PostgresDeltaStore {
	t.Helper()
	dsn := getTestDSN(t)
	s, err := NewPostgresDeltaStore(dsn, 5)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })

	ctx := context.Background()
	if err := s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	// clean up
	s.db.ExecContext(ctx, "DELETE FROM dep_pragmas")
	s.db.ExecContext(ctx, "DELETE FROM test_entries")
	s.db.ExecContext(ctx, "DELETE FROM snapshots")
	s.db.ExecContext(ctx, "DELETE FROM markers")
	return s
}

func TestPostgresSaveAndLoadSnapshot(t *testing.T) {
	s := setupPG(t)
	ctx := context.Background()

	err := s.SaveSnapshot(ctx, Snapshot{
		CommitSHA: "abc123",
		IsFull:    true,
		BlobKey:   "snapshots/abc123.jsonl.gz",
	})
	if err != nil {
		t.Fatal(err)
	}

	snap, err := s.LoadLatestSnapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if snap == nil || snap.CommitSHA != "abc123" || snap.BlobKey != "snapshots/abc123.jsonl.gz" {
		t.Fatalf("unexpected: %+v", snap)
	}
}

func TestPostgresSaveDelta(t *testing.T) {
	s := setupPG(t)
	ctx := context.Background()

	// need a parent snapshot first
	s.SaveSnapshot(ctx, Snapshot{CommitSHA: "parent1", IsFull: true, BlobKey: "k"})
	time.Sleep(10 * time.Millisecond)
	before := time.Now()
	time.Sleep(10 * time.Millisecond)

	err := s.SaveDelta(ctx, "delta1", "parent1", []DeltaEntry{
		{FilePath: "a.py", NodeID: "t1", Markers: 1},
	}, []DepPragma{
		{TestFile: "a.py", DepPrefix: "utils.py"},
	})
	if err != nil {
		t.Fatal(err)
	}

	deltas, err := s.LoadDeltasAfter(ctx, before)
	if err != nil {
		t.Fatal(err)
	}
	if len(deltas) != 1 {
		t.Fatalf("expected 1 delta, got %d", len(deltas))
	}
	if len(deltas[0].Entries) != 1 || deltas[0].Entries[0].NodeID != "t1" {
		t.Fatalf("bad entries: %+v", deltas[0].Entries)
	}
	if len(deltas[0].Pragmas) != 1 {
		t.Fatalf("bad pragmas: %+v", deltas[0].Pragmas)
	}
}

func TestPostgresMarkers(t *testing.T) {
	s := setupPG(t)
	ctx := context.Background()

	id, err := s.SaveMarker(ctx, "unit")
	if err != nil {
		t.Fatal(err)
	}
	if id != 0 {
		t.Fatalf("expected 0, got %d", id)
	}

	id2, err := s.SaveMarker(ctx, "slow")
	if err != nil {
		t.Fatal(err)
	}
	if id2 != 1 {
		t.Fatalf("expected 1, got %d", id2)
	}

	// idempotent
	id3, _ := s.SaveMarker(ctx, "unit")
	if id3 != 0 {
		t.Fatalf("expected 0 for duplicate, got %d", id3)
	}

	names, err := s.LoadMarkers(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(names) != 2 || names[0] != "unit" || names[1] != "slow" {
		t.Fatalf("unexpected: %v", names)
	}
}

func TestPostgresDeleteBefore(t *testing.T) {
	s := setupPG(t)
	ctx := context.Background()

	s.SaveSnapshot(ctx, Snapshot{CommitSHA: "old", IsFull: true, BlobKey: "k"})
	time.Sleep(10 * time.Millisecond)
	cutoff := time.Now()
	time.Sleep(10 * time.Millisecond)
	s.SaveSnapshot(ctx, Snapshot{CommitSHA: "new", IsFull: true, BlobKey: "k2"})

	err := s.DeleteBefore(ctx, cutoff)
	if err != nil {
		t.Fatal(err)
	}

	snap, _ := s.LoadLatestSnapshot(ctx)
	if snap == nil || snap.CommitSHA != "new" {
		t.Fatalf("expected 'new', got %+v", snap)
	}
}

func TestPostgresImplementsInterface(t *testing.T) {
	var _ DeltaStore = (*PostgresDeltaStore)(nil)
}
