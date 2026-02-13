package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	_ "github.com/lib/pq"
)

type PostgresDeltaStore struct {
	db *sql.DB
}

func NewPostgresDeltaStore(dsn string, maxConns int) (*PostgresDeltaStore, error) {
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		return nil, fmt.Errorf("open: %w", err)
	}
	db.SetMaxOpenConns(maxConns)

	if err := db.Ping(); err != nil {
		db.Close()
		return nil, fmt.Errorf("ping: %w", err)
	}

	return &PostgresDeltaStore{db: db}, nil
}

func (p *PostgresDeltaStore) Close() error {
	return p.db.Close()
}

// Migrate creates the schema if not present.
func (p *PostgresDeltaStore) Migrate(ctx context.Context) error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS markers (
			id    SERIAL PRIMARY KEY,
			name  TEXT UNIQUE NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS snapshots (
			commit_sha  TEXT PRIMARY KEY,
			parent_sha  TEXT,
			is_full     BOOLEAN NOT NULL,
			blob_key    TEXT,
			created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
		)`,
		`CREATE TABLE IF NOT EXISTS test_entries (
			commit_sha  TEXT NOT NULL REFERENCES snapshots(commit_sha) ON DELETE CASCADE,
			file_path   TEXT NOT NULL,
			node_id     TEXT NOT NULL,
			markers     BIGINT NOT NULL,
			PRIMARY KEY (commit_sha, file_path, node_id)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_entries_sha ON test_entries(commit_sha)`,
		`CREATE TABLE IF NOT EXISTS dep_pragmas (
			commit_sha  TEXT NOT NULL REFERENCES snapshots(commit_sha) ON DELETE CASCADE,
			test_file   TEXT NOT NULL,
			dep_prefix  TEXT NOT NULL,
			PRIMARY KEY (commit_sha, test_file, dep_prefix)
		)`,
	}
	for _, stmt := range stmts {
		if _, err := p.db.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("migrate: %w", err)
		}
	}
	return nil
}

func (p *PostgresDeltaStore) SaveSnapshot(ctx context.Context, snap Snapshot) error {
	_, err := p.db.ExecContext(ctx,
		`INSERT INTO snapshots (commit_sha, parent_sha, is_full, blob_key, created_at)
		 VALUES ($1, $2, $3, $4, $5)
		 ON CONFLICT (commit_sha) DO UPDATE SET is_full=$3, blob_key=$4, created_at=$5`,
		snap.CommitSHA, nullStr(snap.ParentSHA), snap.IsFull, nullStr(snap.BlobKey), coalesceTime(snap.CreatedAt))
	return err
}

func (p *PostgresDeltaStore) SaveDelta(ctx context.Context, commitSHA, parentSHA string, entries []DeltaEntry, pragmas []DepPragma) error {
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	now := time.Now()
	_, err = tx.ExecContext(ctx,
		`INSERT INTO snapshots (commit_sha, parent_sha, is_full, created_at) VALUES ($1, $2, false, $3)
		 ON CONFLICT (commit_sha) DO NOTHING`,
		commitSHA, nullStr(parentSHA), now)
	if err != nil {
		return err
	}

	for _, e := range entries {
		_, err = tx.ExecContext(ctx,
			`INSERT INTO test_entries (commit_sha, file_path, node_id, markers) VALUES ($1, $2, $3, $4)
			 ON CONFLICT DO NOTHING`,
			commitSHA, e.FilePath, e.NodeID, e.Markers)
		if err != nil {
			return err
		}
	}

	for _, p := range pragmas {
		_, err = tx.ExecContext(ctx,
			`INSERT INTO dep_pragmas (commit_sha, test_file, dep_prefix) VALUES ($1, $2, $3)
			 ON CONFLICT DO NOTHING`,
			commitSHA, p.TestFile, p.DepPrefix)
		if err != nil {
			return err
		}
	}

	return tx.Commit()
}

func (p *PostgresDeltaStore) LoadLatestSnapshot(ctx context.Context) (*Snapshot, error) {
	row := p.db.QueryRowContext(ctx,
		`SELECT commit_sha, parent_sha, is_full, blob_key, created_at
		 FROM snapshots WHERE is_full = true ORDER BY created_at DESC LIMIT 1`)

	var s Snapshot
	var parentSHA, blobKey sql.NullString
	err := row.Scan(&s.CommitSHA, &parentSHA, &s.IsFull, &blobKey, &s.CreatedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	s.ParentSHA = parentSHA.String
	s.BlobKey = blobKey.String
	return &s, nil
}

func (p *PostgresDeltaStore) LoadDeltasAfter(ctx context.Context, after time.Time) ([]Delta, error) {
	rows, err := p.db.QueryContext(ctx,
		`SELECT commit_sha, parent_sha, created_at
		 FROM snapshots WHERE is_full = false AND created_at > $1
		 ORDER BY created_at ASC`, after)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var deltas []Delta
	for rows.Next() {
		var s Snapshot
		var parentSHA sql.NullString
		if err := rows.Scan(&s.CommitSHA, &parentSHA, &s.CreatedAt); err != nil {
			return nil, err
		}
		s.ParentSHA = parentSHA.String

		entries, err := p.loadEntries(ctx, s.CommitSHA)
		if err != nil {
			return nil, err
		}
		pragmas, err := p.loadPragmas(ctx, s.CommitSHA)
		if err != nil {
			return nil, err
		}
		deltas = append(deltas, Delta{Snapshot: s, Entries: entries, Pragmas: pragmas})
	}
	return deltas, rows.Err()
}

func (p *PostgresDeltaStore) loadEntries(ctx context.Context, commitSHA string) ([]DeltaEntry, error) {
	rows, err := p.db.QueryContext(ctx,
		`SELECT file_path, node_id, markers FROM test_entries WHERE commit_sha = $1`, commitSHA)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var entries []DeltaEntry
	for rows.Next() {
		var e DeltaEntry
		if err := rows.Scan(&e.FilePath, &e.NodeID, &e.Markers); err != nil {
			return nil, err
		}
		entries = append(entries, e)
	}
	return entries, rows.Err()
}

func (p *PostgresDeltaStore) loadPragmas(ctx context.Context, commitSHA string) ([]DepPragma, error) {
	rows, err := p.db.QueryContext(ctx,
		`SELECT test_file, dep_prefix FROM dep_pragmas WHERE commit_sha = $1`, commitSHA)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var pragmas []DepPragma
	for rows.Next() {
		var dp DepPragma
		if err := rows.Scan(&dp.TestFile, &dp.DepPrefix); err != nil {
			return nil, err
		}
		pragmas = append(pragmas, dp)
	}
	return pragmas, rows.Err()
}

func (p *PostgresDeltaStore) DeleteBefore(ctx context.Context, before time.Time) error {
	_, err := p.db.ExecContext(ctx,
		`DELETE FROM snapshots WHERE created_at < $1`, before)
	return err
}

func (p *PostgresDeltaStore) SaveMarker(ctx context.Context, name string) (int, error) {
	_, err := p.db.ExecContext(ctx,
		`INSERT INTO markers (name) VALUES ($1) ON CONFLICT (name) DO NOTHING`, name)
	if err != nil {
		return 0, err
	}
	var id int
	err = p.db.QueryRowContext(ctx, `SELECT id FROM markers WHERE name = $1`, name).Scan(&id)
	return id - 1, err // 0-indexed
}

func (p *PostgresDeltaStore) LoadMarkers(ctx context.Context) ([]string, error) {
	rows, err := p.db.QueryContext(ctx, `SELECT name FROM markers ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var names []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			return nil, err
		}
		names = append(names, n)
	}
	return names, rows.Err()
}

func nullStr(s string) sql.NullString {
	if s == "" {
		return sql.NullString{}
	}
	return sql.NullString{String: s, Valid: true}
}

func coalesceTime(t time.Time) time.Time {
	if t.IsZero() {
		return time.Now()
	}
	return t
}
