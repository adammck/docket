package collector

import (
	"context"

	"github.com/adammck/docket/internal/types"
)

// StubCollector is a test double that returns canned data.
type StubCollector struct {
	// Files maps target path → collected files for that target.
	Files map[string][]types.CollectedFile

	// Classification maps file path → FileClass.
	Classification map[string]types.FileClass

	Sep      string
	Patterns []string
}

func (s *StubCollector) Collect(ctx context.Context, targets []string) ([]types.CollectedFile, error) {
	var result []types.CollectedFile
	for _, t := range targets {
		if files, ok := s.Files[t]; ok {
			result = append(result, files...)
		}
	}
	return result, nil
}

func (s *StubCollector) ClassifyFile(path string) types.FileClass {
	if c, ok := s.Classification[path]; ok {
		return c
	}
	return types.Ignore
}

func (s *StubCollector) TestFilePattern() []string {
	if s.Patterns != nil {
		return s.Patterns
	}
	return []string{"test_*.py", "*_test.py"}
}

func (s *StubCollector) Separator() string {
	if s.Sep != "" {
		return s.Sep
	}
	return "::"
}
