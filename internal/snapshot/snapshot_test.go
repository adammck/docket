package snapshot

import (
	"bytes"
	"testing"
	"time"

	"github.com/adammck/docket/internal/types"
)

func TestRoundTrip(t *testing.T) {
	markers := []string{"unit", "slow", "integration"}
	entries := []types.TestEntry{
		{NodeID: "TestClass::test_one", Markers: 5},
		{NodeID: "TestClass::test_two", Markers: 3},
		{NodeID: "test_standalone", Markers: 1},
	}
	files := []FileEntry{
		{FilePath: "pkg/foo/test_bar.py", Tests: entries[:2]},
		{FilePath: "pkg/foo/test_baz.py", Tests: entries[2:]},
	}
	pragmas := []PragmaEntry{
		{TestFile: "pkg/foo/test_bar.py", DepPrefix: "pkg/foo/utils.py"},
	}

	var buf bytes.Buffer
	err := Write(&buf, Header{
		Markers:   markers,
		CommitSHA: "abc123",
		CreatedAt: time.Date(2025, 1, 15, 3, 0, 0, 0, time.UTC),
	}, files, pragmas)
	if err != nil {
		t.Fatal(err)
	}

	h, gotFiles, gotPragmas, err := Read(&buf)
	if err != nil {
		t.Fatal(err)
	}

	if len(h.Markers) != 3 || h.CommitSHA != "abc123" {
		t.Fatalf("bad header: %+v", h)
	}
	if len(gotFiles) != 2 {
		t.Fatalf("expected 2 files, got %d", len(gotFiles))
	}
	if gotFiles[0].FilePath != "pkg/foo/test_bar.py" || len(gotFiles[0].Tests) != 2 {
		t.Fatalf("bad file 0: %+v", gotFiles[0])
	}
	if gotFiles[1].Tests[0].Markers != 1 {
		t.Fatalf("bad markers: %d", gotFiles[1].Tests[0].Markers)
	}
	if len(gotPragmas) != 1 || gotPragmas[0].TestFile != "pkg/foo/test_bar.py" {
		t.Fatalf("bad pragmas: %+v", gotPragmas)
	}
}

func TestRoundTripEmpty(t *testing.T) {
	var buf bytes.Buffer
	err := Write(&buf, Header{
		Markers:   nil,
		CommitSHA: "empty",
		CreatedAt: time.Now(),
	}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}

	h, files, pragmas, err := Read(&buf)
	if err != nil {
		t.Fatal(err)
	}
	if h.CommitSHA != "empty" {
		t.Fatal("bad commit")
	}
	if len(files) != 0 {
		t.Fatalf("expected 0 files, got %d", len(files))
	}
	if len(pragmas) != 0 {
		t.Fatalf("expected 0 pragmas, got %d", len(pragmas))
	}
}

func TestRoundTripNoPragmas(t *testing.T) {
	var buf bytes.Buffer
	files := []FileEntry{
		{FilePath: "a.py", Tests: []types.TestEntry{{NodeID: "t1", Markers: 1}}},
	}
	err := Write(&buf, Header{CommitSHA: "np", CreatedAt: time.Now()}, files, nil)
	if err != nil {
		t.Fatal(err)
	}

	_, gotFiles, gotPragmas, err := Read(&buf)
	if err != nil {
		t.Fatal(err)
	}
	if len(gotFiles) != 1 {
		t.Fatal("wrong files")
	}
	if len(gotPragmas) != 0 {
		t.Fatal("expected no pragmas")
	}
}
