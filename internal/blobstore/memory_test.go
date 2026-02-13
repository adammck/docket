package blobstore

import (
	"bytes"
	"context"
	"io"
	"testing"
)

func TestPutAndGet(t *testing.T) {
	s := NewMemoryBlobStore()
	ctx := context.Background()

	err := s.Put(ctx, "key1", bytes.NewReader([]byte("hello")))
	if err != nil {
		t.Fatal(err)
	}

	rc, err := s.Get(ctx, "key1")
	if err != nil {
		t.Fatal(err)
	}
	defer rc.Close()

	data, _ := io.ReadAll(rc)
	if string(data) != "hello" {
		t.Fatalf("expected 'hello', got %q", data)
	}
}

func TestGetNotFound(t *testing.T) {
	s := NewMemoryBlobStore()
	_, err := s.Get(context.Background(), "missing")
	if err == nil {
		t.Fatal("expected error for missing key")
	}
}

func TestDelete(t *testing.T) {
	s := NewMemoryBlobStore()
	ctx := context.Background()

	s.Put(ctx, "key1", bytes.NewReader([]byte("data")))
	s.Delete(ctx, "key1")

	_, err := s.Get(ctx, "key1")
	if err == nil {
		t.Fatal("expected error after delete")
	}
}

func TestDeleteNonexistent(t *testing.T) {
	s := NewMemoryBlobStore()
	err := s.Delete(context.Background(), "nope")
	if err != nil {
		t.Fatal("delete of nonexistent should not error")
	}
}

func TestOverwrite(t *testing.T) {
	s := NewMemoryBlobStore()
	ctx := context.Background()

	s.Put(ctx, "k", bytes.NewReader([]byte("v1")))
	s.Put(ctx, "k", bytes.NewReader([]byte("v2")))

	rc, _ := s.Get(ctx, "k")
	defer rc.Close()
	data, _ := io.ReadAll(rc)
	if string(data) != "v2" {
		t.Fatalf("expected 'v2', got %q", data)
	}
}

func TestImplementsInterface(t *testing.T) {
	var _ BlobStore = (*MemoryBlobStore)(nil)
}
