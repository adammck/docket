package blobstore

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestFileBlobStore_PutGetDelete(t *testing.T) {
	dir := t.TempDir()
	s := NewFileBlobStore(dir)
	ctx := context.Background()

	data := []byte("hello world")
	if err := s.Put(ctx, "a/b/c.txt", bytes.NewReader(data)); err != nil {
		t.Fatal(err)
	}

	// verify file on disk
	got, err := os.ReadFile(filepath.Join(dir, "a/b/c.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, data) {
		t.Fatalf("on disk: got %q, want %q", got, data)
	}

	// Get
	rc, err := s.Get(ctx, "a/b/c.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer rc.Close()
	gotBytes, _ := io.ReadAll(rc)
	if !bytes.Equal(gotBytes, data) {
		t.Fatalf("Get: got %q, want %q", gotBytes, data)
	}

	// Delete
	if err := s.Delete(ctx, "a/b/c.txt"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(ctx, "a/b/c.txt"); err == nil {
		t.Fatal("expected error after delete")
	}
}

func TestFileBlobStore_GetNotFound(t *testing.T) {
	dir := t.TempDir()
	s := NewFileBlobStore(dir)
	_, err := s.Get(context.Background(), "nonexistent")
	if err == nil {
		t.Fatal("expected error")
	}
}

func TestFileBlobStore_PutOverwrite(t *testing.T) {
	dir := t.TempDir()
	s := NewFileBlobStore(dir)
	ctx := context.Background()

	s.Put(ctx, "key", bytes.NewReader([]byte("v1")))
	s.Put(ctx, "key", bytes.NewReader([]byte("v2")))

	rc, _ := s.Get(ctx, "key")
	defer rc.Close()
	got, _ := io.ReadAll(rc)
	if string(got) != "v2" {
		t.Fatalf("got %q, want %q", got, "v2")
	}
}
