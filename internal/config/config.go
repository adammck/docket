package config

import (
	"fmt"
	"io"
	"os"
	"time"

	"gopkg.in/yaml.v3"
)

type Config struct {
	Git       GitConfig       `yaml:"git"`
	Indexing  IndexingConfig  `yaml:"indexing"`
	Server   ServerConfig    `yaml:"server"`
	Postgres PostgresConfig  `yaml:"postgres"`
	Blobstore BlobstoreConfig `yaml:"blobstore"`
	GC       GCConfig        `yaml:"gc"`
}

type GitConfig struct {
	CloneURL     string        `yaml:"clone_url"`
	ClonePath    string        `yaml:"clone_path"`
	PollInterval time.Duration `yaml:"poll_interval"`
	FetchTimeout time.Duration `yaml:"fetch_timeout"`
}

type IndexingConfig struct {
	MaxAncestorWalk   int           `yaml:"max_ancestor_walk"`
	CollectionWorkers int           `yaml:"collection_workers"`
	CollectionTimeout time.Duration `yaml:"collection_timeout"`
	Collector         string        `yaml:"collector"`
}

type ServerConfig struct {
	Listen string `yaml:"listen"`
}

type PostgresConfig struct {
	DSN      string `yaml:"dsn"`
	MaxConns int    `yaml:"max_conns"`
}

type BlobstoreConfig struct {
	Backend     string `yaml:"backend"`      // "s3", "file", or "memory"
	Path        string `yaml:"path"`         // for file backend
	Bucket      string `yaml:"bucket"`       // for s3 backend
	Prefix      string `yaml:"prefix"`       // for s3 backend
	Region      string `yaml:"region"`       // for s3 backend
	EndpointURL string `yaml:"endpoint_url"` // for s3-compatible services
	PathStyle   bool   `yaml:"path_style"`   // for s3-compatible services
}

type GCConfig struct {
	Retention        time.Duration `yaml:"retention"`
	RefTTL           time.Duration `yaml:"ref_ttl"`
	RefSweepInterval time.Duration `yaml:"ref_sweep_interval"`
	MaxRefs          int           `yaml:"max_refs"`
}

func Load(path string) (*Config, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open config: %w", err)
	}
	defer f.Close()
	return Parse(f)
}

func Parse(r io.Reader) (*Config, error) {
	var cfg Config
	if err := yaml.NewDecoder(r).Decode(&cfg); err != nil {
		return nil, fmt.Errorf("parse config: %w", err)
	}
	setDefaults(&cfg)
	return &cfg, nil
}

func setDefaults(cfg *Config) {
	if cfg.Git.FetchTimeout == 0 {
		cfg.Git.FetchTimeout = 5 * time.Minute
	}
	if cfg.Indexing.MaxAncestorWalk == 0 {
		cfg.Indexing.MaxAncestorWalk = 100
	}
	if cfg.Indexing.CollectionWorkers == 0 {
		cfg.Indexing.CollectionWorkers = 8
	}
	if cfg.Indexing.CollectionTimeout == 0 {
		cfg.Indexing.CollectionTimeout = 2 * time.Minute
	}
	if cfg.Indexing.Collector == "" {
		cfg.Indexing.Collector = "pytest"
	}
	if cfg.Server.Listen == "" {
		cfg.Server.Listen = ":8080"
	}
	if cfg.Postgres.MaxConns == 0 {
		cfg.Postgres.MaxConns = 10
	}
	if cfg.Blobstore.Backend == "" {
		cfg.Blobstore.Backend = "memory"
	}
	if cfg.GC.Retention == 0 {
		cfg.GC.Retention = 14 * 24 * time.Hour
	}
	if cfg.GC.RefTTL == 0 {
		cfg.GC.RefTTL = 48 * time.Hour
	}
	if cfg.GC.RefSweepInterval == 0 {
		cfg.GC.RefSweepInterval = 10 * time.Minute
	}
	if cfg.GC.MaxRefs == 0 {
		cfg.GC.MaxRefs = 10000
	}
}

func Validate(cfg *Config) error {
	if cfg.Git.CloneURL == "" {
		return fmt.Errorf("git.clone_url is required")
	}
	if cfg.Git.ClonePath == "" {
		return fmt.Errorf("git.clone_path is required")
	}
	return nil
}
