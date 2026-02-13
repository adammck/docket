package types

type FileClass int

const (
	Ignore   FileClass = iota
	Test               // invalidate this file only
	Config             // invalidate the containing package
	Conftest           // invalidate this directory and below
)

type TestEntry struct {
	NodeID  string
	Markers uint64
}

type CollectedFile struct {
	FilePath   string
	Tests      []TestEntry
	DepPragmas []string
}
