//go:build e2e

package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/testcontainers/testcontainers-go/modules/minio"
	"github.com/testcontainers/testcontainers-go/modules/postgres"

	"github.com/adammck/docket/internal/blobstore"
	"github.com/adammck/docket/internal/collector"
	"github.com/adammck/docket/internal/gitclient"
	"github.com/adammck/docket/internal/index"
	"github.com/adammck/docket/internal/marker"
	"github.com/adammck/docket/internal/server"
	"github.com/adammck/docket/internal/store"
)

const pythonPath = "/opt/homebrew/bin/python3"

var (
	venvPython string
	pgDSN      string
	s3Endpoint string
	s3User     string
	s3Pass     string
)

func TestMain(m *testing.M) {
	ctx := context.Background()

	// --- python venv ---

	venvDir, err := os.MkdirTemp("", "docket-e2e-venv-*")
	if err != nil {
		fmt.Fprintf(os.Stderr, "tmpdir: %v\n", err)
		os.Exit(1)
	}
	defer os.RemoveAll(venvDir)

	log.Println("creating venv...")
	if out, err := exec.Command(pythonPath, "-m", "venv", venvDir).CombinedOutput(); err != nil {
		fmt.Fprintf(os.Stderr, "venv: %s: %v\n", out, err)
		os.Exit(1)
	}
	venvPython = filepath.Join(venvDir, "bin", "python3")

	log.Println("installing pytest...")
	if out, err := exec.Command(venvPython, "-m", "pip", "install", "-q", "pytest").CombinedOutput(); err != nil {
		fmt.Fprintf(os.Stderr, "pip install pytest: %s: %v\n", out, err)
		os.Exit(1)
	}

	// --- postgres container ---

	log.Println("starting postgres container...")
	pgCtr, err := postgres.Run(ctx,
		"postgres:16-alpine",
		postgres.WithDatabase("docket_e2e"),
		postgres.WithUsername("docket"),
		postgres.WithPassword("docket"),
		postgres.BasicWaitStrategies(),
	)
	if err != nil {
		fmt.Fprintf(os.Stderr, "postgres container: %v\n", err)
		os.Exit(1)
	}
	defer pgCtr.Terminate(ctx)

	pgDSN, err = pgCtr.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		fmt.Fprintf(os.Stderr, "postgres connection string: %v\n", err)
		os.Exit(1)
	}
	log.Printf("postgres: %s", pgDSN)

	// run schema migration
	ds, err := store.NewPostgresDeltaStore(pgDSN, 5)
	if err != nil {
		fmt.Fprintf(os.Stderr, "connect test db: %v\n", err)
		os.Exit(1)
	}
	if err := ds.Migrate(ctx); err != nil {
		fmt.Fprintf(os.Stderr, "migrate: %v\n", err)
		os.Exit(1)
	}
	ds.Close()

	// --- minio container ---

	log.Println("starting minio container...")
	minioCtr, err := minio.Run(ctx,
		"minio/minio:RELEASE.2024-01-16T16-07-38Z",
		minio.WithUsername("minioadmin"),
		minio.WithPassword("minioadmin"),
	)
	if err != nil {
		fmt.Fprintf(os.Stderr, "minio container: %v\n", err)
		os.Exit(1)
	}
	defer minioCtr.Terminate(ctx)

	s3Endpoint, err = minioCtr.ConnectionString(ctx)
	if err != nil {
		fmt.Fprintf(os.Stderr, "minio connection string: %v\n", err)
		os.Exit(1)
	}
	s3User = minioCtr.Username
	s3Pass = minioCtr.Password
	log.Printf("minio: %s", s3Endpoint)

	// create test bucket via minio mc (exec into container)
	_, _, err = minioCtr.Exec(ctx, []string{
		"mc", "alias", "set", "local", "http://localhost:9000", s3User, s3Pass,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "mc alias: %v\n", err)
		os.Exit(1)
	}
	exitCode, _, err := minioCtr.Exec(ctx, []string{"mc", "mb", "local/docket-test"})
	if err != nil || exitCode != 0 {
		fmt.Fprintf(os.Stderr, "mc mb: exit=%d err=%v\n", exitCode, err)
		os.Exit(1)
	}

	os.Exit(m.Run())
}

// test helpers

type testRepo struct {
	dir string
	t   *testing.T
}

func newTestRepo(t *testing.T) *testRepo {
	t.Helper()
	dir := t.TempDir()
	r := &testRepo{dir: dir, t: t}
	r.git("init", "-b", "main")
	r.git("config", "user.name", "test")
	r.git("config", "user.email", "test@test.com")
	return r
}

func (r *testRepo) git(args ...string) string {
	r.t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = r.dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		r.t.Fatalf("git %v: %s: %v", args, out, err)
	}
	return strings.TrimSpace(string(out))
}

func (r *testRepo) write(name, content string) {
	r.t.Helper()
	p := filepath.Join(r.dir, name)
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		r.t.Fatal(err)
	}
}

func (r *testRepo) commit(msg string) string {
	r.t.Helper()
	r.git("add", ".")
	r.git("commit", "-m", msg)
	cmd := exec.Command("git", "-C", r.dir, "rev-parse", "HEAD")
	out, _ := cmd.Output()
	return strings.TrimSpace(string(out))
}

func truncateTables(t *testing.T) {
	t.Helper()
	ds, err := store.NewPostgresDeltaStore(pgDSN, 5)
	if err != nil {
		t.Fatal(err)
	}
	defer ds.Close()
	// re-migrate to ensure clean state
	if err := ds.Migrate(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func sorted(ss []string) []string {
	out := make([]string, len(ss))
	copy(out, ss)
	sort.Strings(out)
	return out
}

func newS3Blobs(t *testing.T) blobstore.BlobStore {
	t.Helper()
	ctx := context.Background()
	s3blobs, err := blobstore.NewS3BlobStore(ctx, blobstore.S3Options{
		Bucket:      "docket-test",
		Prefix:      fmt.Sprintf("test-%s/", t.Name()),
		Region:      "us-east-1",
		EndpointURL: "http://" + s3Endpoint,
		AccessKey:   s3User,
		SecretKey:   s3Pass,
		PathStyle:   true,
	})
	if err != nil {
		t.Fatal(err)
	}
	return s3blobs
}

// the main e2e test

func TestFullFlow(t *testing.T) {
	truncateTables(t)
	ctx := context.Background()

	// set up test repo structure
	repo := newTestRepo(t)

	// pkg/alpha with conftest, tests, and pyproject.toml
	repo.write("pkg/alpha/conftest.py", `import pytest

@pytest.fixture
def greeting():
    return "hello"
`)
	repo.write("pkg/alpha/test_basic.py", `import pytest

def test_one(greeting):
    assert greeting == "hello"

@pytest.mark.slow
def test_two():
    pass
`)
	repo.write("pkg/alpha/pyproject.toml", `[tool.pytest.ini_options]
markers = ["slow: marks tests as slow"]
`)
	// pkg/beta
	repo.write("pkg/beta/test_other.py", `def test_three():
    pass
`)

	sha1 := repo.commit("initial: alpha + beta test files")

	// wire up components
	ds, err := store.NewPostgresDeltaStore(pgDSN, 5)
	if err != nil {
		t.Fatal(err)
	}
	defer ds.Close()

	blobs := newS3Blobs(t)

	markers := marker.New()
	coll := &collector.PytestCollector{
		PythonPath: venvPython,
		RepoRoot:   repo.dir,
		Markers:    markers,
	}

	git := gitclient.New(repo.dir)
	idx := index.New(coll, git, ds, blobs, markers)

	// step 1: full index of sha1
	if err := idx.IndexCommit(ctx, sha1, true); err != nil {
		t.Fatalf("IndexCommit sha1: %v", err)
	}

	// step 2: QueryTests — all tests at sha1
	allTests, err := idx.QueryTests(ctx, sha1, "", nil)
	if err != nil {
		t.Fatalf("QueryTests all: %v", err)
	}
	allSorted := sorted(allTests)
	t.Logf("all tests at sha1: %v", allSorted)
	if len(allSorted) != 3 {
		t.Fatalf("expected 3 tests, got %d: %v", len(allSorted), allSorted)
	}

	// verify expected test IDs
	expectAll := sorted([]string{
		"pkg/alpha/test_basic.py::test_one",
		"pkg/alpha/test_basic.py::test_two",
		"pkg/beta/test_other.py::test_three",
	})
	for i, want := range expectAll {
		if allSorted[i] != want {
			t.Errorf("test %d: got %q, want %q", i, allSorted[i], want)
		}
	}

	// step 3: QueryTests with marker filter — only slow
	slowTests, err := idx.QueryTests(ctx, sha1, "", []string{"slow"})
	if err != nil {
		t.Fatalf("QueryTests slow: %v", err)
	}
	if len(slowTests) != 1 {
		t.Fatalf("expected 1 slow test, got %d: %v", len(slowTests), slowTests)
	}
	if slowTests[0] != "pkg/alpha/test_basic.py::test_two" {
		t.Fatalf("expected test_two, got %q", slowTests[0])
	}

	// step 4: add a new test file in alpha, commit
	repo.write("pkg/alpha/test_new.py", `def test_four():
    pass
`)
	sha2 := repo.commit("add test_new.py to alpha")

	// step 5: delta index of sha2
	if err := idx.IndexCommit(ctx, sha2, false); err != nil {
		t.Fatalf("IndexCommit sha2 (delta): %v", err)
	}

	// step 6: QueryTests with base_ref — should return only alpha tests (changed package)
	changedTests, err := idx.QueryTests(ctx, sha2, sha1, nil)
	if err != nil {
		t.Fatalf("QueryTests changed: %v", err)
	}
	changedSorted := sorted(changedTests)
	t.Logf("changed tests (sha1..sha2): %v", changedSorted)

	// only alpha package changed, so we should only get alpha tests
	for _, ct := range changedSorted {
		if !strings.HasPrefix(ct, "pkg/alpha/") {
			t.Errorf("unexpected non-alpha test in changed set: %s", ct)
		}
	}
	// should include the new test
	found := false
	for _, ct := range changedSorted {
		if ct == "pkg/alpha/test_new.py::test_four" {
			found = true
		}
	}
	if !found {
		t.Errorf("expected test_four in changed set: %v", changedSorted)
	}

	// step 7: verify all tests at sha2
	allSha2, err := idx.QueryTests(ctx, sha2, "", nil)
	if err != nil {
		t.Fatalf("QueryTests all sha2: %v", err)
	}
	if len(allSha2) != 4 {
		t.Fatalf("expected 4 tests at sha2, got %d: %v", len(allSha2), sorted(allSha2))
	}

	// step 8: compact and restore round-trip (snapshot goes to S3, read back from S3)
	if err := idx.Compact(ctx, sha2); err != nil {
		t.Fatalf("Compact: %v", err)
	}

	// create a fresh index and restore from persisted state
	markers2 := marker.New()
	coll2 := &collector.PytestCollector{
		PythonPath: venvPython,
		RepoRoot:   repo.dir,
		Markers:    markers2,
	}
	idx2 := index.New(coll2, git, ds, blobs, markers2)
	if err := idx2.Restore(ctx); err != nil {
		t.Fatalf("Restore: %v", err)
	}

	restoredTests, err := idx2.QueryTests(ctx, sha2, "", nil)
	if err != nil {
		t.Fatalf("QueryTests after restore: %v", err)
	}
	if len(restoredTests) != 4 {
		t.Fatalf("expected 4 tests after restore, got %d: %v", len(restoredTests), sorted(restoredTests))
	}
	restoredSorted := sorted(restoredTests)
	allSha2Sorted := sorted(allSha2)
	for i := range restoredSorted {
		if restoredSorted[i] != allSha2Sorted[i] {
			t.Errorf("restore mismatch at %d: got %q, want %q", i, restoredSorted[i], allSha2Sorted[i])
		}
	}

	// step 9: verify through HTTP API
	t.Run("HTTP", func(t *testing.T) {
		srv := server.New(idx)
		ts := httptest.NewServer(srv)
		defer ts.Close()

		// POST /tests — all tests
		body, _ := json.Marshal(map[string]interface{}{"ref": sha2})
		resp, err := http.Post(ts.URL+"/tests", "application/json", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != 200 {
			t.Fatalf("expected 200, got %d", resp.StatusCode)
		}
		var testsResp struct {
			Tests      []string `json:"tests"`
			RefIndexed bool     `json:"ref_indexed"`
		}
		json.NewDecoder(resp.Body).Decode(&testsResp)
		if len(testsResp.Tests) != 4 {
			t.Fatalf("HTTP: expected 4 tests, got %d: %v", len(testsResp.Tests), testsResp.Tests)
		}
		if !testsResp.RefIndexed {
			t.Fatal("HTTP: ref should already be indexed")
		}

		// POST /tests with base_ref
		body, _ = json.Marshal(map[string]interface{}{"ref": sha2, "base_ref": sha1})
		resp2, err := http.Post(ts.URL+"/tests", "application/json", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		defer resp2.Body.Close()
		var changedResp struct {
			Tests []string `json:"tests"`
		}
		json.NewDecoder(resp2.Body).Decode(&changedResp)
		for _, ct := range changedResp.Tests {
			if !strings.HasPrefix(ct, "pkg/alpha/") {
				t.Errorf("HTTP: unexpected non-alpha test: %s", ct)
			}
		}

		// POST /tests with markers
		body, _ = json.Marshal(map[string]interface{}{"ref": sha2, "markers": []string{"slow"}})
		resp3, err := http.Post(ts.URL+"/tests", "application/json", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		defer resp3.Body.Close()
		var markerResp struct {
			Tests []string `json:"tests"`
		}
		json.NewDecoder(resp3.Body).Decode(&markerResp)
		if len(markerResp.Tests) != 1 {
			t.Fatalf("HTTP markers: expected 1, got %d: %v", len(markerResp.Tests), markerResp.Tests)
		}

		// GET /status
		resp4, err := http.Get(ts.URL + "/status")
		if err != nil {
			t.Fatal(err)
		}
		defer resp4.Body.Close()
		var statusResp struct {
			RefCount int `json:"ref_count"`
		}
		json.NewDecoder(resp4.Body).Decode(&statusResp)
		if statusResp.RefCount < 2 {
			t.Fatalf("HTTP status: expected at least 2 refs, got %d", statusResp.RefCount)
		}

		// POST /gc
		body, _ = json.Marshal(map[string]interface{}{"ref": sha2})
		resp5, err := http.Post(ts.URL+"/gc", "application/json", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		defer resp5.Body.Close()
		if resp5.StatusCode != 200 {
			t.Fatalf("HTTP gc: expected 200, got %d", resp5.StatusCode)
		}
	})
}
