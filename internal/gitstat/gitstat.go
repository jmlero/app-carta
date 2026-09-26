// Package gitstat reads recent history and uncommitted work from git as
// per-file line counts.
package gitstat

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jmlero/app-carta/internal/model"
)

const maxCommits = 5000

// Collector caches commit history per HEAD so repeated scans only re-read
// the worktree.
type Collector struct {
	mu      sync.Mutex
	key     string
	commits []model.Commit
}

// Collect returns branch, head and commits of the last `days` days, newest
// first, with uncommitted changes as a leading worktree pseudo-commit.
// keep filters which files count; agent detects coding agents.
func (c *Collector) Collect(root string, days int, keep func(string) bool, agent func(...string) string) (*model.Git, error) {
	g := &model.Git{Since: time.Now().AddDate(0, 0, -days)}
	head, _ := git(root, "rev-parse", "--short", "HEAD")
	g.Head = strings.TrimSpace(head)
	branch, _ := git(root, "rev-parse", "--abbrev-ref", "HEAD")
	g.Branch = strings.TrimSpace(branch)

	if wt := worktree(root, g.Head != "", keep); wt != nil {
		g.Commits = append(g.Commits, *wt)
	}
	if g.Head == "" {
		return g, nil
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	key := fmt.Sprintf("%s|%d", g.Head, days)
	if c.key != key {
		commits, err := history(root, g.Since, keep, agent)
		if err != nil {
			return nil, err
		}
		c.key, c.commits = key, commits
	}
	g.Commits = append(g.Commits, c.commits...)
	return g, nil
}

func git(root string, args ...string) (string, error) {
	out, err := exec.Command("git", append([]string{"-C", root}, args...)...).Output()
	return string(out), err
}

const (
	recSep   = "\x1e"
	fieldSep = "\x1f"
)

func history(root string, since time.Time, keep func(string) bool, agent func(...string) string) ([]model.Commit, error) {
	format := "--format=" + recSep + strings.Join([]string{"%H", "%at", "%an", "%ae", "%s", "%(trailers:key=Co-authored-by,valueonly,separator=%x1d)"}, fieldSep)
	out, err := git(root, "log", "--no-merges", "--relative", "--numstat", "--summary",
		"--since="+since.Format(time.RFC3339), "-n", strconv.Itoa(maxCommits), format)
	if err != nil {
		return nil, fmt.Errorf("git log: %w", err)
	}
	var commits []model.Commit
	for _, rec := range strings.Split(out, recSep) {
		header, body, _ := strings.Cut(rec, "\n")
		f := strings.Split(header, fieldSep)
		if len(f) < 6 {
			continue
		}
		ts, _ := strconv.ParseInt(f[1], 10, 64)
		c := model.Commit{Hash: f[0][:min(10, len(f[0]))], Time: time.Unix(ts, 0), Author: f[2], Subject: f[4]}
		coAuthors := strings.Split(f[5], "\x1d")
		c.Agent = agent(append([]string{f[2], f[3]}, coAuthors...)...)
		created := map[string]bool{}
		for _, line := range strings.Split(body, "\n") {
			if p, ok := strings.CutPrefix(strings.TrimSpace(line), "create mode "); ok {
				if _, file, ok := strings.Cut(p, " "); ok {
					created[file] = true
				}
			}
		}
		for _, line := range strings.Split(body, "\n") {
			parts := strings.SplitN(line, "\t", 3)
			if len(parts) != 3 || parts[0] == "-" {
				continue // not a numstat line, or a binary file
			}
			add, err1 := strconv.Atoi(parts[0])
			del, err2 := strconv.Atoi(parts[1])
			p := renamedPath(parts[2])
			if err1 != nil || err2 != nil || !keep(p) {
				continue
			}
			c.Changes = append(c.Changes, model.Change{Path: p, Added: add, Deleted: del, New: created[p]})
		}
		if len(c.Changes) > 0 {
			commits = append(commits, c)
		}
	}
	return commits, nil
}

// renamedPath resolves numstat rename notation ("a/{old => new}/f.go" or
// "old.go => new.go") to the new path.
func renamedPath(p string) string {
	if i := strings.Index(p, "{"); i >= 0 {
		if j := strings.Index(p[i:], "}"); j >= 0 {
			inner := p[i+1 : i+j]
			if _, to, ok := strings.Cut(inner, " => "); ok {
				return strings.ReplaceAll(p[:i]+to+p[i+j+1:], "//", "/")
			}
		}
	}
	if _, to, ok := strings.Cut(p, " => "); ok {
		return to
	}
	return p
}

// worktree summarises uncommitted changes (staged, unstaged, untracked).
func worktree(root string, hasHead bool, keep func(string) bool) *model.Commit {
	c := &model.Commit{Hash: "worktree", Time: time.Now(), Subject: "Uncommitted changes", Worktree: true}
	if hasHead {
		out, _ := git(root, "diff", "--numstat", "--relative", "HEAD")
		for _, line := range strings.Split(out, "\n") {
			parts := strings.SplitN(line, "\t", 3)
			if len(parts) != 3 || parts[0] == "-" {
				continue
			}
			add, _ := strconv.Atoi(parts[0])
			del, _ := strconv.Atoi(parts[1])
			if p := renamedPath(parts[2]); keep(p) {
				c.Changes = append(c.Changes, model.Change{Path: p, Added: add, Deleted: del})
			}
		}
		// Files added to the index count as new.
		out, _ = git(root, "diff", "--cached", "--name-only", "--diff-filter=A", "--relative", "HEAD")
		added := map[string]bool{}
		for _, p := range strings.Split(strings.TrimSpace(out), "\n") {
			added[p] = true
		}
		for i := range c.Changes {
			c.Changes[i].New = added[c.Changes[i].Path]
		}
	}
	args := []string{"ls-files", "-z", "--others", "--exclude-standard"}
	if !hasHead {
		args = append(args, "--cached")
	}
	out, _ := git(root, args...)
	for _, p := range strings.Split(out, "\x00") {
		if p == "" || !keep(p) {
			continue
		}
		c.Changes = append(c.Changes, model.Change{Path: p, Added: lineCount(root, p), New: true})
	}
	if len(c.Changes) == 0 {
		return nil
	}
	// Date the worktree by its most recently touched file, so it is stable
	// between scans and says when work last happened.
	c.Time = time.Time{}
	for _, ch := range c.Changes {
		if st, err := os.Stat(filepath.Join(root, ch.Path)); err == nil && st.ModTime().After(c.Time) {
			c.Time = st.ModTime()
		}
	}
	if c.Time.IsZero() {
		c.Time = time.Now()
	}
	c.Time = c.Time.Truncate(time.Second)
	return c
}

func lineCount(root, p string) int {
	src, err := os.ReadFile(filepath.Join(root, p))
	if err != nil || len(src) == 0 {
		return 0
	}
	n := bytes.Count(src, []byte("\n"))
	if src[len(src)-1] != '\n' {
		n++
	}
	return n
}
