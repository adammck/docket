package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/adammck/docket/internal/blobstore"
	"github.com/adammck/docket/internal/collector"
	"github.com/adammck/docket/internal/gitclient"
	"github.com/adammck/docket/internal/index"
	"github.com/adammck/docket/internal/marker"
	"github.com/adammck/docket/internal/store"
	"github.com/adammck/docket/internal/types"
)

func setupServer(t *testing.T) (*Server, string) {
	t.Helper()

	workDir := t.TempDir()
	cloneDir := t.TempDir()

	run := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=test",
			"GIT_AUTHOR_EMAIL=test@test.com",
			"GIT_COMMITTER_NAME=test",
			"GIT_COMMITTER_EMAIL=test@test.com",
		)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %s: %v", args, out, err)
		}
	}

	write := func(name, content string) {
		t.Helper()
		p := filepath.Join(workDir, name)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(content), 0o644)
	}

	run(workDir, "init", "-b", "main")
	write("pkg/foo/test_a.py", "def test_one(): pass")
	run(workDir, "add", ".")
	run(workDir, "commit", "-m", "initial")

	os.RemoveAll(cloneDir)
	cmd := exec.Command("git", "clone", workDir, cloneDir)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("clone: %s: %v", out, err)
	}

	sha := getSHA(t, cloneDir, "main")

	coll := &collector.StubCollector{
		Classification: map[string]types.FileClass{
			"pkg/foo/test_a.py": types.Test,
		},
		Files: map[string][]types.CollectedFile{
			"pkg/foo": {
				{FilePath: "pkg/foo/test_a.py", Tests: []types.TestEntry{{NodeID: "test_one", Markers: 1}}},
			},
			"pkg/foo/test_a.py": {
				{FilePath: "pkg/foo/test_a.py", Tests: []types.TestEntry{{NodeID: "test_one", Markers: 1}}},
			},
		},
	}

	git := gitclient.New(cloneDir)
	idx := index.New(coll, git, store.NewMemoryDeltaStore(), blobstore.NewMemoryBlobStore(), marker.New())

	// pre-index
	idx.IndexCommit(context.Background(), sha, true)

	return New(idx), sha
}

func getSHA(t *testing.T, dir, ref string) string {
	t.Helper()
	cmd := exec.Command("git", "-C", dir, "rev-parse", ref)
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	return string(out[:40])
}

func TestPostTests(t *testing.T) {
	srv, sha := setupServer(t)

	body, _ := json.Marshal(testsRequest{Ref: sha})
	req := httptest.NewRequest("POST", "/tests", bytes.NewReader(body))
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}

	var resp testsResponse
	json.NewDecoder(w.Body).Decode(&resp)
	if len(resp.Tests) != 1 {
		t.Fatalf("expected 1 test, got %d: %v", len(resp.Tests), resp.Tests)
	}
	if !resp.RefIndexed {
		t.Fatal("ref should have been pre-indexed")
	}
}

func TestPostTestsMissingRef(t *testing.T) {
	srv, _ := setupServer(t)

	body, _ := json.Marshal(testsRequest{})
	req := httptest.NewRequest("POST", "/tests", bytes.NewReader(body))
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, req)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", w.Code)
	}
}

func TestPostIndex(t *testing.T) {
	srv, sha := setupServer(t)

	body, _ := json.Marshal(indexRequest{Ref: sha})
	req := httptest.NewRequest("POST", "/index", bytes.NewReader(body))
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, req)

	if w.Code != http.StatusAccepted {
		t.Fatalf("expected 202, got %d", w.Code)
	}
}

func TestPostIndexMissingRef(t *testing.T) {
	srv, _ := setupServer(t)

	body, _ := json.Marshal(indexRequest{})
	req := httptest.NewRequest("POST", "/index", bytes.NewReader(body))
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, req)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", w.Code)
	}
}

func TestPostGC(t *testing.T) {
	srv, sha := setupServer(t)

	body, _ := json.Marshal(gcRequest{Ref: sha})
	req := httptest.NewRequest("POST", "/gc", bytes.NewReader(body))
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
}

func TestPostGCMissingRef(t *testing.T) {
	srv, _ := setupServer(t)

	body, _ := json.Marshal(gcRequest{})
	req := httptest.NewRequest("POST", "/gc", bytes.NewReader(body))
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, req)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", w.Code)
	}
}

func TestGetStatus(t *testing.T) {
	srv, _ := setupServer(t)

	req := httptest.NewRequest("GET", "/status", nil)
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}

	var resp statusResponse
	json.NewDecoder(w.Body).Decode(&resp)
	if resp.RefCount != 1 {
		t.Fatalf("expected 1 ref, got %d", resp.RefCount)
	}
}

func TestPostTestsBadJSON(t *testing.T) {
	srv, _ := setupServer(t)

	req := httptest.NewRequest("POST", "/tests", bytes.NewReader([]byte("not json")))
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, req)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", w.Code)
	}
}
