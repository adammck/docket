package store

import (
	"context"
	"fmt"
	"sort"
	"sync"
	"time"
)

type MemoryDeltaStore struct {
	mu        sync.Mutex
	snapshots []Snapshot
	deltas    map[string]*Delta // commitSHA → delta
	markers   []string
}

func NewMemoryDeltaStore() *MemoryDeltaStore {
	return &MemoryDeltaStore{
		deltas: make(map[string]*Delta),
	}
}

func (m *MemoryDeltaStore) SaveSnapshot(ctx context.Context, snap Snapshot) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if snap.CreatedAt.IsZero() {
		snap.CreatedAt = time.Now()
	}
	m.snapshots = append(m.snapshots, snap)
	return nil
}

func (m *MemoryDeltaStore) SaveDelta(ctx context.Context, commitSHA, parentSHA string, entries []DeltaEntry, pragmas []DepPragma) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	snap := Snapshot{
		CommitSHA: commitSHA,
		ParentSHA: parentSHA,
		IsFull:    false,
		CreatedAt: time.Now(),
	}
	m.snapshots = append(m.snapshots, snap)
	m.deltas[commitSHA] = &Delta{
		Snapshot: snap,
		Entries:  entries,
		Pragmas:  pragmas,
	}
	return nil
}

func (m *MemoryDeltaStore) LoadLatestSnapshot(ctx context.Context) (*Snapshot, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := len(m.snapshots) - 1; i >= 0; i-- {
		if m.snapshots[i].IsFull {
			s := m.snapshots[i]
			return &s, nil
		}
	}
	return nil, nil
}

func (m *MemoryDeltaStore) LoadDeltasAfter(ctx context.Context, after time.Time) ([]Delta, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var result []Delta
	for _, snap := range m.snapshots {
		if !snap.IsFull && snap.CreatedAt.After(after) {
			if d, ok := m.deltas[snap.CommitSHA]; ok {
				result = append(result, *d)
			}
		}
	}
	sort.Slice(result, func(i, j int) bool {
		return result[i].Snapshot.CreatedAt.Before(result[j].Snapshot.CreatedAt)
	})
	return result, nil
}

func (m *MemoryDeltaStore) DeleteBefore(ctx context.Context, before time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	var kept []Snapshot
	for _, s := range m.snapshots {
		if s.CreatedAt.Before(before) {
			delete(m.deltas, s.CommitSHA)
		} else {
			kept = append(kept, s)
		}
	}
	m.snapshots = kept
	return nil
}

func (m *MemoryDeltaStore) SaveMarker(ctx context.Context, name string) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i, n := range m.markers {
		if n == name {
			return i, nil
		}
	}
	id := len(m.markers)
	if id >= 64 {
		return 0, fmt.Errorf("marker limit exceeded")
	}
	m.markers = append(m.markers, name)
	return id, nil
}

func (m *MemoryDeltaStore) LoadMarkers(ctx context.Context) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]string, len(m.markers))
	copy(out, m.markers)
	return out, nil
}
