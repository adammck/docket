package collector

import (
	"bufio"
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/adammck/docket/internal/marker"
	"github.com/adammck/docket/internal/types"
)

//go:embed plugin.py
var pluginPy []byte

type PytestCollector struct {
	PythonPath string
	PytestArgs []string
	RepoRoot   string
	Markers    *marker.Registry
}

type collectedLine struct {
	FilePath   string   `json:"file_path"`
	NodeID     string   `json:"node_id"`
	MarkerList []string `json:"markers"`
	DepPragmas []string `json:"dep_pragmas,omitempty"`
}

func (p *PytestCollector) Collect(ctx context.Context, targets []string) ([]types.CollectedFile, error) {
	tmpDir, err := os.MkdirTemp("", "docket-plugin-*")
	if err != nil {
		return nil, fmt.Errorf("tmpdir: %w", err)
	}
	defer os.RemoveAll(tmpDir)

	pluginPath := filepath.Join(tmpDir, "docket_collector.py")
	if err := os.WriteFile(pluginPath, pluginPy, 0o644); err != nil {
		return nil, fmt.Errorf("write plugin: %w", err)
	}

	args := []string{"-m", "pytest", "--collect-only", "-p", "docket_collector", "-q", "--no-header", "--rootdir=."}
	args = append(args, p.PytestArgs...)
	args = append(args, targets...)

	cmd := exec.CommandContext(ctx, p.PythonPath, args...)
	cmd.Dir = p.RepoRoot
	// add plugin dir to PYTHONPATH so pytest can import it by module name
	cmd.Env = append(os.Environ(), "PYTHONPATH="+tmpDir)

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("stdout pipe: %w", err)
	}

	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start pytest: %w", err)
	}

	fileMap := make(map[string]*types.CollectedFile)
	var fileOrder []string

	scanner := bufio.NewScanner(stdout)
	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, "{") {
			continue
		}

		var cl collectedLine
		if err := json.Unmarshal([]byte(line), &cl); err != nil {
			continue
		}

		cf, ok := fileMap[cl.FilePath]
		if !ok {
			cf = &types.CollectedFile{FilePath: cl.FilePath}
			fileMap[cl.FilePath] = cf
			fileOrder = append(fileOrder, cl.FilePath)
		}

		mask := p.Markers.Encode(cl.MarkerList)
		cf.Tests = append(cf.Tests, types.TestEntry{
			NodeID:  cl.NodeID,
			Markers: mask,
		})

		if len(cl.DepPragmas) > 0 {
			for _, dp := range cl.DepPragmas {
				resolved := resolvePragma(cl.FilePath, dp)
				cf.DepPragmas = append(cf.DepPragmas, resolved)
			}
		}
	}

	// pytest exits with 0 when the plugin calls pytest.exit(returncode=0)
	cmd.Wait()

	result := make([]types.CollectedFile, 0, len(fileOrder))
	for _, fp := range fileOrder {
		result = append(result, *fileMap[fp])
	}
	return result, nil
}

func (p *PytestCollector) ClassifyFile(path string) types.FileClass {
	base := filepath.Base(path)

	if base == "conftest.py" {
		return types.Conftest
	}
	if base == "pyproject.toml" || base == "pytest.ini" || base == "setup.cfg" {
		return types.Config
	}
	if strings.HasPrefix(base, "test_") && strings.HasSuffix(base, ".py") {
		return types.Test
	}
	if strings.HasSuffix(base, "_test.py") {
		return types.Test
	}
	return types.Ignore
}

func (p *PytestCollector) TestFilePattern() []string {
	return []string{"test_*.py", "*_test.py"}
}

func (p *PytestCollector) Separator() string {
	return "::"
}

// resolvePragma resolves a relative dep pragma path against the test file's directory.
func resolvePragma(testFilePath, pragma string) string {
	dir := filepath.Dir(testFilePath)
	resolved := filepath.Join(dir, pragma)
	resolved = filepath.Clean(resolved)
	// preserve trailing slash for dir matches
	if strings.HasSuffix(pragma, "/") {
		resolved += "/"
	}
	return filepath.ToSlash(resolved)
}
