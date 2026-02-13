package trie

import (
	"strings"

	"github.com/adammck/docket/internal/types"
)

type Node struct {
	segment  string
	children []*Node
	entries  []types.TestEntry // non-nil only at leaf nodes
}

func New() *Node {
	return &Node{}
}

func (n *Node) Insert(path string, entries []types.TestEntry) *Node {
	if len(entries) == 0 {
		return n
	}
	segs := strings.Split(path, "/")
	return n.insert(segs, entries)
}

func (n *Node) insert(segs []string, entries []types.TestEntry) *Node {
	if len(segs) == 0 {
		return &Node{segment: n.segment, children: n.children, entries: entries}
	}

	target := segs[0]
	rest := segs[1:]

	clone := &Node{
		segment:  n.segment,
		children: make([]*Node, len(n.children)),
		entries:  n.entries,
	}
	copy(clone.children, n.children)

	for i, c := range clone.children {
		if c.segment == target {
			clone.children[i] = c.insert(rest, entries)
			return clone
		}
	}

	// child doesn't exist; create path down to leaf
	child := (&Node{segment: target}).insert(rest, entries)
	clone.children = append(clone.children, child)
	return clone
}

func (n *Node) Delete(path string) *Node {
	segs := strings.Split(path, "/")
	result := n.deleteRoot(segs)
	if result == nil {
		return n
	}
	return result
}

// deleteRoot handles deletion at the root level, which must never be pruned.
func (n *Node) deleteRoot(segs []string) *Node {
	target := segs[0]
	rest := segs[1:]

	for i, c := range n.children {
		if c.segment != target {
			continue
		}
		newChild := c.delete(rest)
		if newChild == nil {
			if len(n.children) == 1 {
				return &Node{segment: n.segment, entries: n.entries}
			}
			clone := &Node{
				segment:  n.segment,
				children: make([]*Node, 0, len(n.children)-1),
				entries:  n.entries,
			}
			for j, ch := range n.children {
				if j != i {
					clone.children = append(clone.children, ch)
				}
			}
			return clone
		}
		clone := &Node{
			segment:  n.segment,
			children: make([]*Node, len(n.children)),
			entries:  n.entries,
		}
		copy(clone.children, n.children)
		clone.children[i] = newChild
		return clone
	}

	return nil // path not found
}

func (n *Node) delete(segs []string) *Node {
	if len(segs) == 0 {
		if n.entries == nil {
			return nil // wasn't a leaf here; no-op
		}
		// remove this leaf; if it has children, keep the node
		if len(n.children) > 0 {
			return &Node{segment: n.segment, children: n.children}
		}
		return nil // prune
	}

	target := segs[0]
	rest := segs[1:]

	for i, c := range n.children {
		if c.segment != target {
			continue
		}
		newChild := c.delete(rest)

		if newChild == nil {
			// child was pruned
			if len(n.children) == 1 && n.entries == nil {
				return nil // prune this node too
			}
			clone := &Node{
				segment:  n.segment,
				children: make([]*Node, 0, len(n.children)-1),
				entries:  n.entries,
			}
			for j, ch := range n.children {
				if j != i {
					clone.children = append(clone.children, ch)
				}
			}
			return clone
		}

		// child was modified but not removed
		clone := &Node{
			segment:  n.segment,
			children: make([]*Node, len(n.children)),
			entries:  n.entries,
		}
		copy(clone.children, n.children)
		clone.children[i] = newChild
		return clone
	}

	return nil // path not found
}

func (n *Node) Lookup(path string) []types.TestEntry {
	segs := strings.Split(path, "/")
	cur := n
	for _, seg := range segs {
		found := false
		for _, c := range cur.children {
			if c.segment == seg {
				cur = c
				found = true
				break
			}
		}
		if !found {
			return nil
		}
	}
	return cur.entries
}

type FileResult struct {
	FilePath string
	Tests    []types.TestEntry
}

func (n *Node) Collect() []FileResult {
	var results []FileResult
	n.collect("", &results)
	return results
}

func (n *Node) collect(prefix string, results *[]FileResult) {
	path := prefix
	if n.segment != "" {
		if prefix != "" {
			path = prefix + "/" + n.segment
		} else {
			path = n.segment
		}
	}

	if n.entries != nil {
		*results = append(*results, FileResult{FilePath: path, Tests: n.entries})
	}

	for _, c := range n.children {
		c.collect(path, results)
	}
}

func (n *Node) CollectSubtree(dirPath string) []FileResult {
	cur := n
	if dirPath != "" {
		segs := strings.Split(dirPath, "/")
		for _, seg := range segs {
			found := false
			for _, c := range cur.children {
				if c.segment == seg {
					cur = c
					found = true
					break
				}
			}
			if !found {
				return nil
			}
		}
	}

	var results []FileResult
	prefix := dirPath
	// collect from cur's children (not cur itself, since cur is the dir node)
	if cur.entries != nil {
		results = append(results, FileResult{FilePath: prefix, Tests: cur.entries})
	}
	for _, c := range cur.children {
		c.collect(prefix, &results)
	}
	return results
}

func (n *Node) CollectFiltered(mask uint64) []FileResult {
	var results []FileResult
	n.collectFiltered("", mask, &results)
	return results
}

func (n *Node) collectFiltered(prefix string, mask uint64, results *[]FileResult) {
	path := prefix
	if n.segment != "" {
		if prefix != "" {
			path = prefix + "/" + n.segment
		} else {
			path = n.segment
		}
	}

	if n.entries != nil {
		var matched []types.TestEntry
		for _, e := range n.entries {
			if e.Markers&mask != 0 {
				matched = append(matched, e)
			}
		}
		if len(matched) > 0 {
			*results = append(*results, FileResult{FilePath: path, Tests: matched})
		}
	}

	for _, c := range n.children {
		c.collectFiltered(path, mask, results)
	}
}
