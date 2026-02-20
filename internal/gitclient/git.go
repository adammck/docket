package gitclient

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"strings"
	"sync"

	"github.com/adammck/docket/internal/classify"
)

type Client struct {
	mu       sync.Mutex
	cloneDir string
}

func New(cloneDir string) *Client {
	return &Client{cloneDir: cloneDir}
}

// Init clones a repo. non-bare because the collector needs a working tree.
func Init(ctx context.Context, cloneURL, cloneDir string) (*Client, error) {
	cmd := exec.CommandContext(ctx, "git", "clone", cloneURL, cloneDir)
	if out, err := cmd.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("git clone: %s: %w", out, err)
	}
	return &Client{cloneDir: cloneDir}, nil
}

// Open returns a client for an existing clone.
func Open(cloneDir string) *Client {
	return &Client{cloneDir: cloneDir}
}

// Checkout updates the working tree to the given ref (detached HEAD).
func (c *Client) Checkout(ctx context.Context, ref string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	cmd := exec.CommandContext(ctx, "git", "-C", c.cloneDir, "checkout", "--force", ref)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("git checkout %s: %s: %w", ref, out, err)
	}
	return nil
}

func (c *Client) Fetch(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	cmd := exec.CommandContext(ctx, "git", "-C", c.cloneDir, "fetch", "origin")
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("git fetch: %s: %w", out, err)
	}
	return nil
}

// HasObject checks whether a git object (e.g. a commit SHA) exists in the local repo.
func (c *Client) HasObject(ctx context.Context, sha string) bool {
	cmd := exec.CommandContext(ctx, "git", "-C", c.cloneDir, "cat-file", "-t", sha)
	return cmd.Run() == nil
}

func (c *Client) ResolveRef(ctx context.Context, ref string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", "-C", c.cloneDir, "rev-parse", ref)
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("rev-parse %s: %w", ref, err)
	}
	return strings.TrimSpace(string(out)), nil
}

func (c *Client) Diff(ctx context.Context, base, head string) ([]classify.DiffEntry, error) {
	cmd := exec.CommandContext(ctx, "git", "-C", c.cloneDir, "diff", "--name-status", base+".."+head)
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("git diff: %w", err)
	}
	return parseDiffOutput(out), nil
}

func parseDiffOutput(out []byte) []classify.DiffEntry {
	var entries []classify.DiffEntry
	scanner := bufio.NewScanner(bytes.NewReader(out))
	for scanner.Scan() {
		line := scanner.Text()
		if line == "" {
			continue
		}
		parts := strings.Split(line, "\t")
		if len(parts) < 2 {
			continue
		}
		status := parts[0]
		entry := classify.DiffEntry{Status: status, Path: parts[len(parts)-1]}

		// handle renames: R100\told\tnew
		if strings.HasPrefix(status, "R") {
			entry.Status = "R"
			if len(parts) >= 3 {
				entry.OldPath = parts[1]
				entry.Path = parts[2]
			}
		}
		entries = append(entries, entry)
	}
	return entries
}

// Ancestors walks git history from sha using first-parent-preferred BFS.
// Returns commits in walk order. isIndexed checks if we've already indexed a commit.
// maxWalk limits the number of commits examined.
func (c *Client) Ancestors(ctx context.Context, sha string, maxWalk int, isIndexed func(string) bool) (string, error) {
	visited := make(map[string]struct{})
	type queueItem struct {
		sha         string
		firstParent bool
	}
	queue := []queueItem{{sha: sha, firstParent: true}}

	for i := 0; i < maxWalk && len(queue) > 0; i++ {
		cur := queue[0]
		queue = queue[1:]

		if _, ok := visited[cur.sha]; ok {
			continue
		}
		visited[cur.sha] = struct{}{}

		// skip the initial sha
		if cur.sha != sha && isIndexed(cur.sha) {
			return cur.sha, nil
		}

		parents, err := c.getParents(ctx, cur.sha)
		if err != nil {
			continue
		}

		if len(parents) > 0 {
			// first parent gets priority — prepend to front of queue
			queue = append([]queueItem{{sha: parents[0], firstParent: true}}, queue...)
			for _, p := range parents[1:] {
				queue = append(queue, queueItem{sha: p, firstParent: false})
			}
		}
	}

	return "", fmt.Errorf("no indexed ancestor found within %d commits", maxWalk)
}

func (c *Client) getParents(ctx context.Context, sha string) ([]string, error) {
	cmd := exec.CommandContext(ctx, "git", "-C", c.cloneDir, "rev-parse", sha+"^@")
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	var parents []string
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if line != "" {
			parents = append(parents, line)
		}
	}
	return parents, nil
}

// ListFiles returns all files at the given ref.
func (c *Client) ListFiles(ctx context.Context, ref string) ([]string, error) {
	cmd := exec.CommandContext(ctx, "git", "-C", c.cloneDir, "ls-tree", "-r", "--name-only", ref)
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("ls-tree: %w", err)
	}
	var files []string
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if line != "" {
			files = append(files, line)
		}
	}
	return files, nil
}
