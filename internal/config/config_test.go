package config

import (
	"strings"
	"testing"
	"time"
)

func TestParseMinimal(t *testing.T) {
	yaml := `
git:
  clone_url: "git@github.com:org/repo.git"
  clone_path: "/tmp/repo.git"
`
	cfg, err := Parse(strings.NewReader(yaml))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Git.CloneURL != "git@github.com:org/repo.git" {
		t.Fatalf("unexpected clone_url: %s", cfg.Git.CloneURL)
	}
	if cfg.Git.ClonePath != "/tmp/repo.git" {
		t.Fatalf("unexpected clone_path: %s", cfg.Git.ClonePath)
	}
}

func TestDefaults(t *testing.T) {
	yaml := `
git:
  clone_url: x
  clone_path: y
`
	cfg, err := Parse(strings.NewReader(yaml))
	if err != nil {
		t.Fatal(err)
	}

	if cfg.Server.Listen != ":8080" {
		t.Fatalf("default listen: %s", cfg.Server.Listen)
	}
	if cfg.Indexing.CollectionWorkers != 8 {
		t.Fatalf("default workers: %d", cfg.Indexing.CollectionWorkers)
	}
	if cfg.Indexing.Collector != "pytest" {
		t.Fatalf("default collector: %s", cfg.Indexing.Collector)
	}
	if cfg.GC.RefTTL != 48*time.Hour {
		t.Fatalf("default ref_ttl: %v", cfg.GC.RefTTL)
	}
	if cfg.GC.MaxRefs != 10000 {
		t.Fatalf("default max_refs: %d", cfg.GC.MaxRefs)
	}
	if cfg.Postgres.MaxConns != 10 {
		t.Fatalf("default max_conns: %d", cfg.Postgres.MaxConns)
	}
}

func TestParseOverrides(t *testing.T) {
	yaml := `
git:
  clone_url: x
  clone_path: y
  poll_interval: 30s
server:
  listen: ":9090"
indexing:
  collection_workers: 4
  collector: stub
gc:
  ref_ttl: 24h
  max_refs: 5000
`
	cfg, err := Parse(strings.NewReader(yaml))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Git.PollInterval != 30*time.Second {
		t.Fatalf("poll_interval: %v", cfg.Git.PollInterval)
	}
	if cfg.Server.Listen != ":9090" {
		t.Fatalf("listen: %s", cfg.Server.Listen)
	}
	if cfg.Indexing.CollectionWorkers != 4 {
		t.Fatalf("workers: %d", cfg.Indexing.CollectionWorkers)
	}
	if cfg.Indexing.Collector != "stub" {
		t.Fatalf("collector: %s", cfg.Indexing.Collector)
	}
	if cfg.GC.RefTTL != 24*time.Hour {
		t.Fatalf("ref_ttl: %v", cfg.GC.RefTTL)
	}
	if cfg.GC.MaxRefs != 5000 {
		t.Fatalf("max_refs: %d", cfg.GC.MaxRefs)
	}
}

func TestValidateMissingURL(t *testing.T) {
	cfg := &Config{Git: GitConfig{ClonePath: "/tmp/x"}}
	if err := Validate(cfg); err == nil {
		t.Fatal("expected error for missing clone_url")
	}
}

func TestValidateMissingPath(t *testing.T) {
	cfg := &Config{Git: GitConfig{CloneURL: "x"}}
	if err := Validate(cfg); err == nil {
		t.Fatal("expected error for missing clone_path")
	}
}

func TestValidateOK(t *testing.T) {
	cfg := &Config{Git: GitConfig{CloneURL: "x", ClonePath: "y"}}
	if err := Validate(cfg); err != nil {
		t.Fatal(err)
	}
}

func TestParseInvalidYAML(t *testing.T) {
	_, err := Parse(strings.NewReader("{{{invalid"))
	if err == nil {
		t.Fatal("expected error for invalid yaml")
	}
}
