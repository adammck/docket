package snapshot

import (
	"bufio"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"time"

	"github.com/adammck/docket/internal/types"
)

type Header struct {
	Type      string    `json:"type"`
	Markers   []string  `json:"markers"`
	CommitSHA string    `json:"commit_sha"`
	CreatedAt time.Time `json:"created_at"`
}

type FileEntry struct {
	FilePath string             `json:"file_path"`
	Tests    []types.TestEntry  `json:"-"`
}

type testEntryJSON struct {
	FilePath string `json:"file_path"`
	NodeID   string `json:"node_id"`
	Markers  uint64 `json:"markers"`
}

type pragmaDelimJSON struct {
	Type string `json:"type"`
}

type PragmaEntry struct {
	TestFile  string `json:"test_file"`
	DepPrefix string `json:"dep_prefix"`
}

// Write serializes a snapshot as gzipped JSONL.
func Write(w io.Writer, h Header, files []FileEntry, pragmas []PragmaEntry) error {
	gw := gzip.NewWriter(w)
	enc := json.NewEncoder(gw)

	h.Type = "header"
	if err := enc.Encode(h); err != nil {
		return fmt.Errorf("encode header: %w", err)
	}

	for _, f := range files {
		for _, te := range f.Tests {
			if err := enc.Encode(testEntryJSON{
				FilePath: f.FilePath,
				NodeID:   te.NodeID,
				Markers:  te.Markers,
			}); err != nil {
				return fmt.Errorf("encode entry: %w", err)
			}
		}
	}

	if len(pragmas) > 0 {
		if err := enc.Encode(pragmaDelimJSON{Type: "dep_pragmas"}); err != nil {
			return fmt.Errorf("encode pragma delimiter: %w", err)
		}
		for _, p := range pragmas {
			if err := enc.Encode(p); err != nil {
				return fmt.Errorf("encode pragma: %w", err)
			}
		}
	}

	return gw.Close()
}

// Read deserializes a gzipped JSONL snapshot.
func Read(r io.Reader) (Header, []FileEntry, []PragmaEntry, error) {
	gr, err := gzip.NewReader(r)
	if err != nil {
		return Header{}, nil, nil, fmt.Errorf("gzip: %w", err)
	}
	defer gr.Close()

	scanner := bufio.NewScanner(gr)

	// header
	if !scanner.Scan() {
		return Header{}, nil, nil, fmt.Errorf("empty snapshot")
	}
	var h Header
	if err := json.Unmarshal(scanner.Bytes(), &h); err != nil {
		return Header{}, nil, nil, fmt.Errorf("decode header: %w", err)
	}

	// entries and pragmas
	fileMap := make(map[string]*FileEntry)
	var fileOrder []string
	var pragmas []PragmaEntry
	inPragmas := false

	for scanner.Scan() {
		line := scanner.Bytes()

		if !inPragmas {
			var delim pragmaDelimJSON
			if json.Unmarshal(line, &delim) == nil && delim.Type == "dep_pragmas" {
				inPragmas = true
				continue
			}

			var te testEntryJSON
			if err := json.Unmarshal(line, &te); err != nil {
				return Header{}, nil, nil, fmt.Errorf("decode entry: %w", err)
			}
			fe, ok := fileMap[te.FilePath]
			if !ok {
				fe = &FileEntry{FilePath: te.FilePath}
				fileMap[te.FilePath] = fe
				fileOrder = append(fileOrder, te.FilePath)
			}
			fe.Tests = append(fe.Tests, types.TestEntry{NodeID: te.NodeID, Markers: te.Markers})
		} else {
			var p PragmaEntry
			if err := json.Unmarshal(line, &p); err != nil {
				return Header{}, nil, nil, fmt.Errorf("decode pragma: %w", err)
			}
			pragmas = append(pragmas, p)
		}
	}

	files := make([]FileEntry, 0, len(fileOrder))
	for _, fp := range fileOrder {
		files = append(files, *fileMap[fp])
	}

	return h, files, pragmas, scanner.Err()
}
