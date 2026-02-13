package store

import (
	"context"
	"time"
)

type Snapshot struct {
	CommitSHA string
	ParentSHA string // empty for full snapshots
	IsFull    bool
	BlobKey   string // only set when IsFull
	CreatedAt time.Time
}

type DeltaEntry struct {
	FilePath string
	NodeID   string
	Markers  int64
}

type DepPragma struct {
	TestFile  string
	DepPrefix string
}

type Delta struct {
	Snapshot Snapshot
	Entries  []DeltaEntry
	Pragmas  []DepPragma
}

type DeltaStore interface {
	SaveSnapshot(ctx context.Context, snap Snapshot) error
	SaveDelta(ctx context.Context, commitSHA, parentSHA string, entries []DeltaEntry, pragmas []DepPragma) error
	LoadLatestSnapshot(ctx context.Context) (*Snapshot, error)
	LoadDeltasAfter(ctx context.Context, after time.Time) ([]Delta, error)
	DeleteBefore(ctx context.Context, before time.Time) error
	SaveMarker(ctx context.Context, name string) (int, error)
	LoadMarkers(ctx context.Context) ([]string, error)
}
