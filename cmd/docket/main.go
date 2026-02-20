package main

import (
	"context"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/adammck/docket/internal/blobstore"
	"github.com/adammck/docket/internal/collector"
	"github.com/adammck/docket/internal/config"
	"github.com/adammck/docket/internal/gitclient"
	"github.com/adammck/docket/internal/index"
	"github.com/adammck/docket/internal/marker"
	"github.com/adammck/docket/internal/server"
	"github.com/adammck/docket/internal/store"
)

func main() {
	cfgPath := flag.String("config", "docket.yaml", "path to config file")
	flag.Parse()

	cfg, err := config.Load(*cfgPath)
	if err != nil {
		log.Fatalf("load config: %v", err)
	}
	if err := config.Validate(cfg); err != nil {
		log.Fatalf("validate config: %v", err)
	}

	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	// git client
	var git *gitclient.Client
	if _, err := os.Stat(cfg.Git.ClonePath); os.IsNotExist(err) {
		git, err = gitclient.Init(ctx, cfg.Git.CloneURL, cfg.Git.ClonePath)
		if err != nil {
			log.Fatalf("git init: %v", err)
		}
	} else {
		git = gitclient.Open(cfg.Git.ClonePath)
	}

	if err := git.Fetch(ctx); err != nil {
		log.Printf("initial fetch: %v", err)
	}

	// delta store
	var deltas store.DeltaStore
	if cfg.Postgres.DSN != "" {
		pg, err := store.NewPostgresDeltaStore(cfg.Postgres.DSN, cfg.Postgres.MaxConns)
		if err != nil {
			log.Fatalf("postgres: %v", err)
		}
		if err := pg.Migrate(ctx); err != nil {
			log.Fatalf("migrate: %v", err)
		}
		deltas = pg
		log.Printf("using postgres delta store")
	} else {
		deltas = store.NewMemoryDeltaStore()
		log.Printf("using in-memory delta store (no postgres.dsn configured)")
	}

	// blob store
	var blobs blobstore.BlobStore
	switch cfg.Blobstore.Backend {
	case "s3":
		if cfg.Blobstore.Bucket == "" {
			log.Fatalf("blobstore.bucket is required when backend is s3")
		}
		s3blobs, err := blobstore.NewS3BlobStore(ctx, blobstore.S3Options{
			Bucket:      cfg.Blobstore.Bucket,
			Prefix:      cfg.Blobstore.Prefix,
			Region:      cfg.Blobstore.Region,
			EndpointURL: cfg.Blobstore.EndpointURL,
			PathStyle:   cfg.Blobstore.PathStyle,
		})
		if err != nil {
			log.Fatalf("s3 blobstore: %v", err)
		}
		blobs = s3blobs
		log.Printf("using s3 blob store: bucket=%s prefix=%s", cfg.Blobstore.Bucket, cfg.Blobstore.Prefix)
	case "file":
		if cfg.Blobstore.Path == "" {
			log.Fatalf("blobstore.path is required when backend is file")
		}
		blobs = blobstore.NewFileBlobStore(cfg.Blobstore.Path)
		log.Printf("using file blob store at %s", cfg.Blobstore.Path)
	default:
		blobs = blobstore.NewMemoryBlobStore()
		log.Printf("using in-memory blob store")
	}

	// collector
	markers := marker.New()
	var coll collector.Collector
	switch cfg.Indexing.Collector {
	case "stub":
		coll = &collector.StubCollector{}
	case "pytest":
		coll = &collector.PytestCollector{
			PythonPath: "python3",
			RepoRoot:   cfg.Git.ClonePath,
			Markers:    markers,
		}
	default:
		log.Fatalf("unknown collector: %s", cfg.Indexing.Collector)
	}

	// index
	idx := index.NewWithWorkers(coll, git, deltas, blobs, markers, cfg.Indexing.CollectionWorkers)

	if err := idx.Restore(ctx); err != nil {
		log.Printf("restore: %v", err)
	}

	// gc sweep goroutine
	go func() {
		ticker := time.NewTicker(cfg.GC.RefSweepInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				evicted := idx.EvictStale(cfg.GC.RefTTL, "")
				if evicted > 0 {
					log.Printf("evicted %d stale refs", evicted)
				}
			case <-ctx.Done():
				return
			}
		}
	}()

	srv := server.New(idx)
	httpSrv := &http.Server{
		Addr:    cfg.Server.Listen,
		Handler: srv,
	}

	go func() {
		<-ctx.Done()
		shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer shutdownCancel()
		httpSrv.Shutdown(shutdownCtx)
	}()

	log.Printf("listening on %s", cfg.Server.Listen)
	if err := httpSrv.ListenAndServe(); err != http.ErrServerClosed {
		log.Fatalf("serve: %v", err)
	}
}
