package blobstore

import (
	"bytes"
	"context"
	"io"
	"os"
	"testing"
)

func s3Store(t *testing.T) *S3BlobStore {
	t.Helper()
	endpoint := os.Getenv("DOCKET_S3_ENDPOINT")
	if endpoint == "" {
		t.Skip("DOCKET_S3_ENDPOINT not set")
	}
	bucket := os.Getenv("DOCKET_S3_BUCKET")
	if bucket == "" {
		bucket = "docket-test"
	}
	ctx := context.Background()
	s, err := NewS3BlobStore(ctx, S3Options{
		Bucket:      bucket,
		Prefix:      "test/",
		Region:      "us-east-1",
		EndpointURL: endpoint,
		AccessKey:   "minioadmin",
		SecretKey:   "minioadmin",
		PathStyle:   true,
	})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestS3PutGetDelete(t *testing.T) {
	s := s3Store(t)
	ctx := context.Background()

	data := []byte("hello s3")
	if err := s.Put(ctx, "a/b/c.txt", bytes.NewReader(data)); err != nil {
		t.Fatal(err)
	}

	rc, err := s.Get(ctx, "a/b/c.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer rc.Close()
	got, _ := io.ReadAll(rc)
	if !bytes.Equal(got, data) {
		t.Fatalf("got %q, want %q", got, data)
	}

	if err := s.Delete(ctx, "a/b/c.txt"); err != nil {
		t.Fatal(err)
	}

	_, err = s.Get(ctx, "a/b/c.txt")
	if err == nil {
		t.Fatal("expected error after delete")
	}
}

func TestS3Overwrite(t *testing.T) {
	s := s3Store(t)
	ctx := context.Background()

	s.Put(ctx, "key", bytes.NewReader([]byte("v1")))
	s.Put(ctx, "key", bytes.NewReader([]byte("v2")))

	rc, err := s.Get(ctx, "key")
	if err != nil {
		t.Fatal(err)
	}
	defer rc.Close()
	got, _ := io.ReadAll(rc)
	if string(got) != "v2" {
		t.Fatalf("got %q, want %q", got, "v2")
	}

	s.Delete(ctx, "key")
}

func TestS3Prefix(t *testing.T) {
	s := s3Store(t)
	ctx := context.Background()
	defer s.Delete(ctx, "prefixed")

	if err := s.Put(ctx, "prefixed", bytes.NewReader([]byte("data"))); err != nil {
		t.Fatal(err)
	}
	// the actual S3 key should be "test/prefixed" (prefix from s3Store)
	if s.fullKey("prefixed") != "test/prefixed" {
		t.Fatalf("fullKey: got %q, want %q", s.fullKey("prefixed"), "test/prefixed")
	}
}

func TestS3ImplementsInterface(t *testing.T) {
	var _ BlobStore = (*S3BlobStore)(nil)
}
