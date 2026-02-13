package depindex

import "strings"

// Index is an inverted index: dep prefix → set of test files.
type Index struct {
	// exact maps exact file paths to sets of test files.
	exact map[string]map[string]struct{}
	// dirs maps directory prefixes (with trailing /) to sets of test files.
	dirs map[string]map[string]struct{}
	// byTestFile maps test file → set of prefixes it registered, for removal.
	byTestFile map[string]map[string]struct{}
}

func New() *Index {
	return &Index{
		exact:      make(map[string]map[string]struct{}),
		dirs:       make(map[string]map[string]struct{}),
		byTestFile: make(map[string]map[string]struct{}),
	}
}

func (idx *Index) Add(testFile, prefix string) {
	if _, ok := idx.byTestFile[testFile]; !ok {
		idx.byTestFile[testFile] = make(map[string]struct{})
	}
	idx.byTestFile[testFile][prefix] = struct{}{}

	if strings.HasSuffix(prefix, "/") {
		if _, ok := idx.dirs[prefix]; !ok {
			idx.dirs[prefix] = make(map[string]struct{})
		}
		idx.dirs[prefix][testFile] = struct{}{}
	} else {
		if _, ok := idx.exact[prefix]; !ok {
			idx.exact[prefix] = make(map[string]struct{})
		}
		idx.exact[prefix][testFile] = struct{}{}
	}
}

func (idx *Index) Remove(testFile string) {
	prefixes, ok := idx.byTestFile[testFile]
	if !ok {
		return
	}
	for prefix := range prefixes {
		if strings.HasSuffix(prefix, "/") {
			if s, ok := idx.dirs[prefix]; ok {
				delete(s, testFile)
				if len(s) == 0 {
					delete(idx.dirs, prefix)
				}
			}
		} else {
			if s, ok := idx.exact[prefix]; ok {
				delete(s, testFile)
				if len(s) == 0 {
					delete(idx.exact, prefix)
				}
			}
		}
	}
	delete(idx.byTestFile, testFile)
}

// Lookup returns all test files that depend on the given changed file path.
func (idx *Index) Lookup(changedPath string) []string {
	seen := make(map[string]struct{})

	if s, ok := idx.exact[changedPath]; ok {
		for tf := range s {
			seen[tf] = struct{}{}
		}
	}

	for dirPrefix, s := range idx.dirs {
		if strings.HasPrefix(changedPath, dirPrefix) {
			for tf := range s {
				seen[tf] = struct{}{}
			}
		}
	}

	result := make([]string, 0, len(seen))
	for tf := range seen {
		result = append(result, tf)
	}
	return result
}
