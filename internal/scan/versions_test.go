package scan

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestCompareReconstructsBothVersionsWithoutChangingWorktree(t *testing.T) {
	root := t.TempDir()
	git(t, root, "init", "-q", "-b", "main")
	write(t, root, map[string]string{
		"package.json":           `{"name":"old-name","dependencies":{"pg":"8"}}`,
		"src/main.ts":            "import { run } from '@/legacy/job';\nrun();\n",
		"src/legacy/job.ts":      "export function run() {}\n",
		"src/legacy/job.test.ts": "test('run', () => {});\n",
		"tsconfig.json":          `{"compilerOptions":{"paths":{"@/*":["src/*"]}}}`,
	})
	git(t, root, "add", "-A")
	gitAt(t, root, "2020-01-01T00:00:00Z", "commit", "-q", "-m", "First version")
	git(t, root, "tag", "-a", "v1", "-m", "Version one")
	git(t, root, "branch", "previous")
	git(t, root, "rm", "-r", "src/legacy")
	write(t, root, map[string]string{
		"package.json":    `{"name":"new-name","dependencies":{"redis":"4"}}`,
		"src/main.ts":     "import { run } from './jobs/job';\nrun();\n",
		"src/jobs/job.ts": "import { createClient } from 'redis';\nexport function run() { createClient(); }\n",
	})
	git(t, root, "add", "-A")
	git(t, root, "commit", "-q", "-m", "Second version")
	write(t, root, map[string]string{"src/main.ts": "uncommitted edit\n", "src/untracked.ts": "untracked\n"})
	status := func() string {
		t.Helper()
		o, err := exec.Command("git", "-C", root, "status", "--porcelain=v1").Output()
		if err != nil {
			t.Fatal(err)
		}
		return string(o)
	}
	before := status()
	s, _ := New(root, 90)
	c, err := s.Compare(context.Background(), "v1", "main")
	if err != nil {
		t.Fatal(err)
	}
	if c.From.Revision.Hash == c.To.Revision.Hash || c.From.Revision.Subject != "First version" {
		t.Fatalf("wrong revisions: %+v", c)
	}
	old, next := c.From.Model, c.To.Model
	if old.Totals.Files != 3 || old.Totals.LOC != 4 || old.Totals.TestLOC != 1 || next.Totals.Files != 2 || next.Totals.LOC != 4 {
		t.Fatalf("wrong snapshot metrics: before=%+v after=%+v", old.Totals, next.Totals)
	}
	if old.Containers[0].Name != "old-name" || next.Containers[0].Name != "new-name" {
		t.Fatal("snapshots must read their own manifests")
	}
	if !hasRelation(old, "old-name:src", "old-name:src/legacy") || !hasRelation(next, "new-name:src/jobs", "ext:redis") {
		t.Fatalf("snapshot imports or tsconfig not reconstructed: old=%+v next=%+v", old.Relations, next.Relations)
	}
	changes := map[string]string{}
	for _, f := range c.Files {
		changes[f.Path] = f.Status
	}
	if changes["src/main.ts"] != "modified" || changes["src/jobs/job.ts"] != "added" || changes["src/legacy/job.ts"] != "removed" {
		t.Fatalf("wrong source changes: %+v", changes)
	}
	if _, ok := changes["src/untracked.ts"]; ok {
		t.Fatal("uncommitted files leaked into comparison")
	}
	if status() != before {
		t.Fatal("comparison changed the working tree")
	}
	contents, _ := os.ReadFile(filepath.Join(root, "src/main.ts"))
	if string(contents) != "uncommitted edit\n" {
		t.Fatal("comparison overwrote uncommitted edits")
	}
	reverse, err := s.Compare(context.Background(), "HEAD", "previous")
	if err != nil || reverse.From.Model.Totals.Files != 2 || reverse.To.Model.Totals.Files != 3 {
		t.Fatalf("reverse comparison failed: %v", err)
	}
	same, err := s.Compare(context.Background(), "v1", "previous")
	if err != nil || len(same.Files) != 0 {
		t.Fatalf("same revision must have no changes: %v", err)
	}
}

func TestVersionsListsLocalRefsAndCommits(t *testing.T) {
	root := t.TempDir()
	git(t, root, "init", "-q", "-b", "main")
	write(t, root, map[string]string{"main.go": "package main\n"})
	git(t, root, "add", "-A")
	gitAt(t, root, "2020-01-01T00:00:00Z", "commit", "-q", "-m", "Old commit")
	git(t, root, "tag", "-a", "v1", "-m", "Version one")
	s, _ := New(root, 90)
	v, err := s.Versions(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	refs := map[string]bool{}
	for _, r := range v.Refs {
		refs[r.Ref] = true
	}
	if !refs["refs/heads/main"] || !refs["refs/tags/v1"] || len(v.Commits) != 1 || v.Commits[0].Subject != "Old commit" {
		t.Fatalf("wrong version choices: %+v", v)
	}
	if len(v.Commits[0].Hash) < 40 {
		t.Fatal("version choices need full commit hashes")
	}
}

func TestCompareRejectsInvalidRevisionsAndNonGitDirectories(t *testing.T) {
	s, _ := New(t.TempDir(), 90)
	if _, err := s.Versions(context.Background()); err == nil {
		t.Fatal("non-Git project accepted")
	}
	for _, ref := range []string{"", "--help", "bad\x00ref", strings.Repeat("a", 1025), "missing-version"} {
		if _, err := s.Compare(context.Background(), ref, "HEAD"); err == nil {
			t.Fatalf("accepted %q", ref)
		}
	}
}

func TestCompareScopesSnapshotsToTheAnalyzedSubdirectory(t *testing.T) {
	root := t.TempDir()
	git(t, root, "init", "-q", "-b", "main")
	write(t, root, map[string]string{"web/package.json": `{"name":"web"}`, "web/main.ts": "export const x = 1;\n", "other/main.go": "package main\n"})
	git(t, root, "add", "-A")
	git(t, root, "commit", "-q", "-m", "First")
	write(t, root, map[string]string{"web/main.ts": "export const x = 2;\nexport const y = 3;\n", "other/extra.go": "package main\n"})
	git(t, root, "add", "-A")
	git(t, root, "commit", "-q", "-m", "Second")
	s, _ := New(filepath.Join(root, "web"), 90)
	c, err := s.Compare(context.Background(), "HEAD~1", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	if c.From.Model.Totals.LOC != 1 || c.To.Model.Totals.LOC != 2 || c.To.Model.Totals.Files != 1 || len(c.Files) != 1 || c.Files[0].Path != "main.ts" {
		t.Fatalf("comparison leaked files outside the analyzed directory: %+v", c)
	}
}

func TestCompareRejectsOversizedSourceFilesAndCancellation(t *testing.T) {
	root := t.TempDir()
	git(t, root, "init", "-q", "-b", "main")
	write(t, root, map[string]string{"large.ts": strings.Repeat(" ", (16<<20)+1)})
	git(t, root, "add", "-A")
	git(t, root, "commit", "-q", "-m", "Large file")
	s, _ := New(root, 90)
	if _, err := s.Compare(context.Background(), "HEAD", "HEAD"); !errors.Is(err, ErrComparisonTooLarge) {
		t.Fatalf("oversized snapshot accepted: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := s.Compare(ctx, "HEAD", "HEAD"); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled request: %v", err)
	}
}

func TestCompareReportsSourcesReplacedBySymlinksAsRemoved(t *testing.T) {
	root := t.TempDir()
	git(t, root, "init", "-q", "-b", "main")
	write(t, root, map[string]string{"main.ts": "export const value = 1;\n", "target.txt": "not analyzed\n"})
	git(t, root, "add", "-A")
	git(t, root, "commit", "-q", "-m", "Source file")
	git(t, root, "rm", "main.ts")
	if err := os.Symlink("target.txt", filepath.Join(root, "main.ts")); err != nil {
		t.Fatal(err)
	}
	git(t, root, "add", "-A")
	git(t, root, "commit", "-q", "-m", "Symlink")
	s, _ := New(root, 90)
	c, err := s.Compare(context.Background(), "HEAD~1", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	if c.To.Model.Totals.Files != 0 || len(c.Files) != 1 || c.Files[0].Status != "removed" {
		t.Fatalf("a symlink is not an analyzed source file: %+v", c.Files)
	}
}

func TestCompareCountsRepeatedBlobContentsTowardVersionSizeLimit(t *testing.T) {
	root := t.TempDir()
	git(t, root, "init", "-q", "-b", "main")
	write(t, root, map[string]string{"copy0.ts": strings.Repeat(" ", 16<<20)})
	for i := 1; i < 17; i++ {
		if err := os.Link(filepath.Join(root, "copy0.ts"), filepath.Join(root, fmt.Sprintf("copy%d.ts", i))); err != nil {
			t.Fatal(err)
		}
	}
	git(t, root, "add", "-A")
	git(t, root, "commit", "-q", "-m", "Repeated blob")
	s, _ := New(root, 90)
	if _, err := s.Compare(context.Background(), "HEAD", "HEAD"); !errors.Is(err, ErrComparisonTooLarge) {
		t.Fatalf("repeated contents bypassed the per-version limit: %v", err)
	}
}
