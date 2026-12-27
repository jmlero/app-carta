// Package gitstat reads recent history and uncommitted work from git as
// per-file line counts.
package gitstat

import (
	"fmt"
	"os/exec"
	"slices"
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

// Source looks up a scanned regular file without reading its contents again.
type Source func(path string) (lines int, modified time.Time, ok bool)

// Collect returns branch, head and commits of the last `days` days, newest
// first, with uncommitted changes as a leading worktree pseudo-commit.
// keep filters which files count; agent detects coding agents.
func (c *Collector) Collect(root string, days int, keep func(string) bool, agent func(...string) string, source Source) (*model.Git, error) {
	g := &model.Git{Since: time.Now().AddDate(0, 0, -days), Commits: []model.Commit{}}
	concurrently(func() {
		head, _ := git(root, "rev-parse", "--short", "HEAD")
		g.Head = strings.TrimSpace(head)
	}, func() {
		branch, _ := git(root, "symbolic-ref", "--short", "-q", "HEAD")
		g.Branch = strings.TrimSpace(branch)
	})
	if g.Branch == "" && g.Head != "" {
		g.Branch = "HEAD" // detached
	}

	var wt *model.Commit
	var commits []model.Commit
	var err error
	concurrently(func() {
		wt = worktree(root, g.Head != "", keep, source)
	}, func() {
		commits, err = c.history(root, g.Head, days, g.Since, keep, agent)
	})
	if err != nil {
		return nil, err
	}
	if wt != nil {
		g.Commits = append(g.Commits, *wt)
	}
	g.Commits = append(g.Commits, commits...)
	return g, nil
}

// history returns the commits reachable from head, read once per HEAD.
func (c *Collector) history(root, head string, days int, since time.Time, keep func(string) bool, agent func(...string) string) ([]model.Commit, error) {
	if head == "" {
		return nil, nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if key := fmt.Sprintf("%s|%d", head, days); c.key != key {
		commits, err := history(root, since, keep, agent)
		if err != nil {
			return nil, err
		}
		c.key, c.commits = key, commits
	}
	// HEAD can stay fixed for weeks. Keep earlier readers' slices intact
	// and only copy the cache when a commit actually drops out.
	expired := func(commit model.Commit) bool { return commit.Time.Before(since) }
	if slices.ContainsFunc(c.commits, expired) {
		c.commits = slices.DeleteFunc(slices.Clone(c.commits), expired)
	}
	return c.commits, nil
}

// concurrently runs every function and waits for all of them.
func concurrently(fns ...func()) {
	var wg sync.WaitGroup
	for _, fn := range fns {
		wg.Add(1)
		go func() {
			defer wg.Done()
			fn()
		}()
	}
	wg.Wait()
}

func git(root string, args ...string) (string, error) {
	out, err := exec.Command("git", append([]string{"-C", root, "-c", "core.quotePath=false"}, args...)...).Output()
	return string(out), err
}

const (
	recSep   = "\x1e"
	fieldSep = "\x1f"
)

func history(root string, since time.Time, keep func(string) bool, agent func(...string) string) ([]model.Commit, error) {
	format := "--format=" + recSep + strings.Join([]string{"%H", "%ct", "%an", "%ae", "%s", "%(trailers:key=Co-authored-by,valueonly,separator=%x1d)"}, fieldSep)
	out, err := git(root, "log", "--no-merges", "--no-show-signature", "--relative", "--numstat", "--summary",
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
func worktree(root string, hasHead bool, keep func(string) bool, source Source) *model.Commit {
	c := &model.Commit{Hash: "worktree", Subject: "Uncommitted changes", Worktree: true}
	var diff, staged, untracked string
	if hasHead {
		concurrently(func() {
			diff, _ = git(root, "diff", "--numstat", "--relative", "HEAD")
		}, func() { // files added to the index count as new
			staged, _ = git(root, "diff", "--cached", "--name-only", "-z", "--diff-filter=A", "--relative", "HEAD")
		}, func() {
			untracked, _ = git(root, "ls-files", "-z", "--others", "--exclude-standard")
		})
	} else {
		untracked, _ = git(root, "ls-files", "-z", "--others", "--exclude-standard", "--cached")
	}

	added := map[string]bool{}
	for p := range strings.SplitSeq(staged, "\x00") {
		added[p] = true
	}
	for line := range strings.SplitSeq(diff, "\n") {
		parts := strings.SplitN(line, "\t", 3)
		if len(parts) != 3 || parts[0] == "-" {
			continue
		}
		add, _ := strconv.Atoi(parts[0])
		del, _ := strconv.Atoi(parts[1])
		p := renamedPath(parts[2])
		if !keep(p) {
			continue
		}
		_, modified, ok := source(p)
		if !ok && added[p] {
			continue // skip staged links, but keep deletions of tracked sources
		}
		if modified.After(c.Time) {
			c.Time = modified
		}
		c.Changes = append(c.Changes, model.Change{Path: p, Added: add, Deleted: del, New: added[p]})
	}
	for p := range strings.SplitSeq(untracked, "\x00") {
		if p == "" || !keep(p) {
			continue
		}
		lines, modified, ok := source(p)
		if !ok {
			continue
		}
		if modified.After(c.Time) {
			c.Time = modified
		}
		c.Changes = append(c.Changes, model.Change{Path: p, Added: lines, New: true})
	}
	if len(c.Changes) == 0 {
		return nil
	}
	if c.Time.IsZero() {
		c.Time = time.Now()
	}
	c.Time = c.Time.Truncate(time.Second)
	return c
}
