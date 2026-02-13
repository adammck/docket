package collector

import (
	"testing"

	"github.com/adammck/docket/internal/types"
)

func TestPytestClassifyFile(t *testing.T) {
	p := &PytestCollector{}
	tests := []struct {
		path     string
		expected types.FileClass
	}{
		{"pkg/foo/test_bar.py", types.Test},
		{"pkg/foo/bar_test.py", types.Test},
		{"pkg/foo/conftest.py", types.Conftest},
		{"conftest.py", types.Conftest},
		{"pkg/foo/pyproject.toml", types.Config},
		{"pytest.ini", types.Config},
		{"setup.cfg", types.Config},
		{"pkg/foo/utils.py", types.Ignore},
		{"README.md", types.Ignore},
	}

	for _, tt := range tests {
		got := p.ClassifyFile(tt.path)
		if got != tt.expected {
			t.Errorf("ClassifyFile(%q) = %v, want %v", tt.path, got, tt.expected)
		}
	}
}

func TestPytestSeparator(t *testing.T) {
	p := &PytestCollector{}
	if p.Separator() != "::" {
		t.Fatalf("expected '::', got %q", p.Separator())
	}
}

func TestPytestTestFilePattern(t *testing.T) {
	p := &PytestCollector{}
	patterns := p.TestFilePattern()
	if len(patterns) != 2 {
		t.Fatalf("expected 2 patterns, got %d", len(patterns))
	}
}

func TestResolvePragma(t *testing.T) {
	tests := []struct {
		testFile string
		pragma   string
		expected string
	}{
		{"pkg/foo/tests/test_a.py", "utils.py", "pkg/foo/tests/utils.py"},
		{"pkg/foo/tests/test_a.py", "../utils.py", "pkg/foo/utils.py"},
		{"pkg/foo/tests/test_a.py", "../../lib/schemas/", "pkg/lib/schemas/"},
		{"tests/test_a.py", "utils.py", "tests/utils.py"},
		{"test_a.py", "utils.py", "utils.py"},
	}

	for _, tt := range tests {
		got := resolvePragma(tt.testFile, tt.pragma)
		if got != tt.expected {
			t.Errorf("resolvePragma(%q, %q) = %q, want %q", tt.testFile, tt.pragma, got, tt.expected)
		}
	}
}

func TestPytestImplementsCollector(t *testing.T) {
	var _ Collector = (*PytestCollector)(nil)
}
