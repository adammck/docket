package gitclient

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/adammck/docket/internal/classify"
)

// helper to create a temp git repo with some commits, then clone it (non-bare).
func setupRepo(t *testing.T) (cloneDir string, workDir string) {
	t.Helper()

	workDir = t.TempDir()
	cloneDir = t.TempDir()

	gitEnv := append(os.Environ(),
		"GIT_AUTHOR_NAME=test",
		"GIT_AUTHOR_EMAIL=test@test.com",
		"GIT_COMMITTER_NAME=test",
		"GIT_COMMITTER_EMAIL=test@test.com",
		"GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_CONFIG_SYSTEM=/dev/null",
	)

	run := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = gitEnv
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %s: %v", args, out, err)
		}
	}

	write := func(name, content string) {
		t.Helper()
		path := filepath.Join(workDir, name)
		os.MkdirAll(filepath.Dir(path), 0o755)
		os.WriteFile(path, []byte(content), 0o644)
	}

	// init work repo
	run(workDir, "init", "-b", "main")
	write("pkg/foo/test_a.py", "def test_one(): pass")
	run(workDir, "add", ".")
	run(workDir, "commit", "-m", "initial")

	write("pkg/foo/test_b.py", "def test_two(): pass")
	run(workDir, "add", ".")
	run(workDir, "commit", "-m", "add test_b")

	write("pkg/bar/test_c.py", "def test_three(): pass")
	run(workDir, "add", ".")
	run(workDir, "commit", "-m", "add test_c")

	// non-bare clone (collector needs working tree)
	os.RemoveAll(cloneDir)
	cmd := exec.Command("git", "clone", workDir, cloneDir)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("clone: %s: %v", out, err)
	}

	return cloneDir, workDir
}

func TestResolveRef(t *testing.T) {
	cloneDir, _ := setupRepo(t)
	c := New(cloneDir)
	ctx := context.Background()

	sha, err := c.ResolveRef(ctx, "main")
	if err != nil {
		t.Fatal(err)
	}
	if len(sha) != 40 {
		t.Fatalf("expected 40-char sha, got %q", sha)
	}
}

func TestDiff(t *testing.T) {
	cloneDir, _ := setupRepo(t)
	c := New(cloneDir)
	ctx := context.Background()

	// get first and last commit
	cmd := exec.Command("git", "-C", cloneDir, "rev-list", "--reverse", "main")
	out, _ := cmd.Output()
	lines := splitLines(string(out))

	diffs, err := c.Diff(ctx, lines[0], lines[2])
	if err != nil {
		t.Fatal(err)
	}
	if len(diffs) != 2 {
		t.Fatalf("expected 2 diffs, got %d: %+v", len(diffs), diffs)
	}
	if diffs[0].Status != "A" && diffs[1].Status != "A" {
		t.Fatalf("expected adds: %+v", diffs)
	}
}

func TestAncestors(t *testing.T) {
	cloneDir, _ := setupRepo(t)
	c := New(cloneDir)
	ctx := context.Background()

	cmd := exec.Command("git", "-C", cloneDir, "rev-list", "--reverse", "main")
	out, _ := cmd.Output()
	lines := splitLines(string(out))

	first := lines[0]
	last := lines[2]

	// mark first as indexed
	indexed := map[string]bool{first: true}
	ancestor, err := c.Ancestors(ctx, last, 100, func(sha string) bool {
		return indexed[sha]
	})
	if err != nil {
		t.Fatal(err)
	}
	if ancestor != first {
		t.Fatalf("expected %s, got %s", first, ancestor)
	}
}

func TestAncestorsNoMatch(t *testing.T) {
	cloneDir, _ := setupRepo(t)
	c := New(cloneDir)
	ctx := context.Background()

	sha, _ := c.ResolveRef(ctx, "main")
	_, err := c.Ancestors(ctx, sha, 100, func(string) bool { return false })
	if err == nil {
		t.Fatal("expected error when no ancestor indexed")
	}
}

func TestListFiles(t *testing.T) {
	cloneDir, _ := setupRepo(t)
	c := New(cloneDir)
	ctx := context.Background()

	files, err := c.ListFiles(ctx, "main")
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 3 {
		t.Fatalf("expected 3 files, got %d: %v", len(files), files)
	}
}

func TestCheckout(t *testing.T) {
	cloneDir, _ := setupRepo(t)
	c := New(cloneDir)
	ctx := context.Background()

	cmd := exec.Command("git", "-C", cloneDir, "rev-list", "--reverse", "main")
	out, _ := cmd.Output()
	lines := splitLines(string(out))
	first := lines[0]

	// checkout first commit — should only have test_a.py
	if err := c.Checkout(ctx, first); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(cloneDir, "pkg/foo/test_b.py")); !os.IsNotExist(err) {
		t.Fatal("test_b.py should not exist at first commit")
	}
	if _, err := os.Stat(filepath.Join(cloneDir, "pkg/foo/test_a.py")); err != nil {
		t.Fatal("test_a.py should exist at first commit")
	}

	// checkout back to main
	if err := c.Checkout(ctx, "main"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(cloneDir, "pkg/bar/test_c.py")); err != nil {
		t.Fatal("test_c.py should exist at main")
	}
}

func TestHasObject(t *testing.T) {
	cloneDir, _ := setupRepo(t)
	c := New(cloneDir)
	ctx := context.Background()

	sha, _ := c.ResolveRef(ctx, "main")

	if !c.HasObject(ctx, sha) {
		t.Fatal("existing commit should be found")
	}
	if c.HasObject(ctx, "deadbeefdeadbeefdeadbeefdeadbeefdeadbeef") {
		t.Fatal("nonexistent commit should not be found")
	}
}

func TestFetchMakesNewCommitsAvailable(t *testing.T) {
	cloneDir, workDir := setupRepo(t)
	c := New(cloneDir)
	ctx := context.Background()

	// create a new commit in the upstream (workDir) repo
	run := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=test",
			"GIT_AUTHOR_EMAIL=test@test.com",
			"GIT_COMMITTER_NAME=test",
			"GIT_COMMITTER_EMAIL=test@test.com",
			"GIT_CONFIG_GLOBAL=/dev/null",
			"GIT_CONFIG_SYSTEM=/dev/null",
		)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %s: %v", args, out, err)
		}
	}
	p := filepath.Join(workDir, "pkg/foo/test_new.py")
	os.WriteFile(p, []byte("def test_new(): pass"), 0o644)
	run(workDir, "add", ".")
	run(workDir, "commit", "-m", "new commit")

	cmd := exec.Command("git", "-C", workDir, "rev-parse", "HEAD")
	out, _ := cmd.Output()
	newSHA := strings.TrimSpace(string(out))

	// clone doesn't have the new commit yet
	if c.HasObject(ctx, newSHA) {
		t.Fatal("new commit should not exist before fetch")
	}

	if err := c.Fetch(ctx); err != nil {
		t.Fatal(err)
	}

	if !c.HasObject(ctx, newSHA) {
		t.Fatal("new commit should exist after fetch")
	}
}

func TestParseDiffOutput(t *testing.T) {
	tests := []struct {
		input    string
		expected []classify.DiffEntry
	}{
		{
			input: "A\tnew.py\nM\texisting.py\nD\told.py\n",
			expected: []classify.DiffEntry{
				{Status: "A", Path: "new.py"},
				{Status: "M", Path: "existing.py"},
				{Status: "D", Path: "old.py"},
			},
		},
		{
			input: "R100\told_name.py\tnew_name.py\n",
			expected: []classify.DiffEntry{
				{Status: "R", Path: "new_name.py", OldPath: "old_name.py"},
			},
		},
		{
			input:    "",
			expected: nil,
		},
	}

	for _, tt := range tests {
		got := parseDiffOutput([]byte(tt.input))
		if len(got) != len(tt.expected) {
			t.Fatalf("for %q: expected %d entries, got %d", tt.input, len(tt.expected), len(got))
		}
		for i := range got {
			if got[i] != tt.expected[i] {
				t.Errorf("entry %d: expected %+v, got %+v", i, tt.expected[i], got[i])
			}
		}
	}
}

func splitLines(s string) []string {
	var lines []string
	for _, l := range split(s) {
		if l != "" {
			lines = append(lines, l)
		}
	}
	return lines
}

func split(s string) []string {
	return strings.Split(strings.TrimSpace(s), "\n")
}
