package collector

import (
	"context"

	"github.com/adammck/docket/internal/types"
)

type Collector interface {
	Collect(ctx context.Context, targets []string) ([]types.CollectedFile, error)
	ClassifyFile(path string) types.FileClass
	TestFilePattern() []string
	Separator() string
}
