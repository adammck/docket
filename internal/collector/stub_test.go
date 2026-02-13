package collector

import (
	"context"
	"testing"

	"github.com/adammck/docket/internal/types"
)

func TestStubCollect(t *testing.T) {
	s := &StubCollector{
		Files: map[string][]types.CollectedFile{
			"pkg/foo": {
				{FilePath: "pkg/foo/test_a.py", Tests: []types.TestEntry{{NodeID: "t1"}}},
			},
		},
	}

	got, err := s.Collect(context.Background(), []string{"pkg/foo"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].FilePath != "pkg/foo/test_a.py" {
		t.Fatalf("unexpected: %+v", got)
	}
}

func TestStubCollectUnknownTarget(t *testing.T) {
	s := &StubCollector{Files: map[string][]types.CollectedFile{}}
	got, err := s.Collect(context.Background(), []string{"unknown"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Fatalf("expected empty, got %d", len(got))
	}
}

func TestStubClassifyFile(t *testing.T) {
	s := &StubCollector{
		Classification: map[string]types.FileClass{
			"conftest.py": types.Conftest,
			"test_a.py":   types.Test,
		},
	}

	if s.ClassifyFile("conftest.py") != types.Conftest {
		t.Fatal("expected Conftest")
	}
	if s.ClassifyFile("test_a.py") != types.Test {
		t.Fatal("expected Test")
	}
	if s.ClassifyFile("utils.py") != types.Ignore {
		t.Fatal("expected Ignore for unknown")
	}
}

func TestStubTestFilePattern(t *testing.T) {
	s := &StubCollector{}
	p := s.TestFilePattern()
	if len(p) != 2 {
		t.Fatalf("expected 2 default patterns, got %d", len(p))
	}

	s2 := &StubCollector{Patterns: []string{"*_spec.rb"}}
	if s2.TestFilePattern()[0] != "*_spec.rb" {
		t.Fatal("custom patterns not returned")
	}
}

func TestStubSeparator(t *testing.T) {
	s := &StubCollector{}
	if s.Separator() != "::" {
		t.Fatalf("expected default '::', got %q", s.Separator())
	}

	s2 := &StubCollector{Sep: "/"}
	if s2.Separator() != "/" {
		t.Fatalf("expected '/', got %q", s2.Separator())
	}
}

func TestStubImplementsCollector(t *testing.T) {
	var _ Collector = (*StubCollector)(nil)
}
