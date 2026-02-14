package blobstore

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

type FileBlobStore struct {
	dir string
}

func NewFileBlobStore(dir string) *FileBlobStore {
	return &FileBlobStore{dir: dir}
}

func (f *FileBlobStore) Put(_ context.Context, key string, data io.Reader) error {
	p := filepath.Join(f.dir, key)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return fmt.Errorf("mkdir: %w", err)
	}
	tmp, err := os.CreateTemp(filepath.Dir(p), ".tmp-*")
	if err != nil {
		return fmt.Errorf("create temp: %w", err)
	}
	defer func() {
		tmp.Close()
		os.Remove(tmp.Name())
	}()
	if _, err := io.Copy(tmp, data); err != nil {
		return fmt.Errorf("copy: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close: %w", err)
	}
	return os.Rename(tmp.Name(), p)
}

func (f *FileBlobStore) Get(_ context.Context, key string) (io.ReadCloser, error) {
	p := filepath.Join(f.dir, key)
	file, err := os.Open(p)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", key, err)
	}
	return file, nil
}

func (f *FileBlobStore) Delete(_ context.Context, key string) error {
	return os.Remove(filepath.Join(f.dir, key))
}
