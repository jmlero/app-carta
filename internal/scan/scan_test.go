package scan

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"testing"
	"time"

	"github.com/jmlero/app-carta/internal/model"
)

func write(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for p, src := range files {
		full := filepath.Join(root, p)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func git(t *testing.T, root string, args ...string) { gitAt(t, root, "", args...) }

// gitAt runs git with author and committer dates set to date (when given).
func gitAt(t *testing.T, root, date string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", root}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=Dev", "GIT_AUTHOR_EMAIL=dev@example.com", "GIT_COMMITTER_NAME=Dev", "GIT_COMMITTER_EMAIL=dev@example.com")
	if date != "" {
		cmd.Env = append(cmd.Env, "GIT_AUTHOR_DATE="+date, "GIT_COMMITTER_DATE="+date)
	}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

var polyglot = map[string]string{
	"api/go.mod":                         "module example.com/shop/api\n\ngo 1.22\n\nrequire github.com/jackc/pgx/v5 v5.5.0\n",
	"api/cmd/api/main.go":                "package main\n\nimport \"example.com/shop/api/internal/store\"\n\nfunc main() { store.Open() }\n",
	"api/internal/store/s.go":            "package store\n\nimport _ \"github.com/jackc/pgx/v5\"\n\nfunc Open() {}\n",
	"web/package.json":                   `{"name": "@shop/web", "dependencies": {"react": "18", "@shop/ui": "*"}}`,
	"web/tsconfig.json":                  `{ "compilerOptions": { "baseUrl": ".", "paths": { "@/*": ["src/*"] }, }, }`,
	"web/src/main.tsx":                   "import { Button } from '@shop/ui';\nimport { get } from '@/api/client';\nexport const x = get(Button);\n",
	"web/src/api/client.ts":              "export function get(x: unknown) { return x; }\n",
	"ui/package.json":                    `{"name": "@shop/ui"}`,
	"ui/src/index.ts":                    "export function Button() { return null; }\n",
	"worker/pyproject.toml":              "[project]\nname = \"shop-worker\"\ndependencies = [\"redis\"]\n",
	"worker/src/worker/__init__.py":      "",
	"worker/src/worker/main.py":          "from worker.jobs import run\nfrom . import queue\n",
	"worker/src/worker/queue.py":         "import redis\n",
	"worker/src/worker/jobs/__init__.py": "def run():\n    pass\n",
}

func componentIDs(m *model.Model) []string {
	var ids []string
	for _, c := range m.Containers {
		for _, comp := range c.Components {
			ids = append(ids, comp.ID)
		}
	}
	sort.Strings(ids)
	return ids
}

func hasRelation(m *model.Model, from, to string) bool {
	for _, r := range m.Relations {
		if r.From == from && r.To == to {
			return true
		}
	}
	return false
}

func TestScanPolyglotRepository(t *testing.T) {
	root := t.TempDir()
	write(t, root, polyglot)
	s, err := New(root, 90)
	if err != nil {
		t.Fatal(err)
	}
	m, err := s.Scan()
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Containers) != 4 {
		t.Fatalf("containers = %d, want 4: %v", len(m.Containers), componentIDs(m))
	}
	tech := map[string]string{}
	for _, c := range m.Containers {
		tech[c.Name] = c.Technology
	}
	if tech["api"] != "Go" || tech["@shop/web"] != "TypeScript · React" || tech["shop-worker"] != "Python" {
		t.Errorf("technologies = %v", tech)
	}
	for _, rel := range [][2]string{
		{"api:cmd/api", "api:internal/store"},                     // Go module import
		{"api:internal/store", "ext:postgresql"},                  // external system
		{"shop-web:src", "shop-web:src/api"},                      // tsconfig path alias
		{"shop-web:src", "shop-ui:src"},                           // workspace package entry
		{"shop-worker:src/worker", "shop-worker:src/worker/jobs"}, // absolute python import
		{"shop-worker:src/worker", "ext:redis"},                   // python external
	} {
		if !hasRelation(m, rel[0], rel[1]) {
			t.Errorf("missing relation %s → %s; have %+v", rel[0], rel[1], m.Relations)
		}
	}
	if m.Git != nil {
		t.Errorf("expected no git data outside a repository")
	}
}

func TestScanActivityAndBaselines(t *testing.T) {
	root := t.TempDir()
	write(t, root, polyglot)
	git(t, root, "init", "-q", "-b", "main")
	git(t, root, "add", "-A")
	gitAt(t, root, "2020-01-01T00:00:00", "commit", "-q", "-m", "initial")
	write(t, root, map[string]string{
		"api/internal/auth/auth.go": "package auth\n\nfunc Check() bool { return true }\n",
		"api/cmd/api/main.go":       "package main\n\nimport (\n\t\"example.com/shop/api/internal/auth\"\n\t\"example.com/shop/api/internal/store\"\n)\n\nfunc main() { store.Open(); auth.Check() }\n",
	})
	git(t, root, "add", "-A")
	git(t, root, "commit", "-q", "-m", "Add auth\n\nCo-Authored-By: Claude <noreply@anthropic.com>")
	write(t, root, map[string]string{"api/internal/auth/extra.go": "package auth\n\nfunc Extra() {}\n"})

	s, err := New(root, 90)
	if err != nil {
		t.Fatal(err)
	}
	m, err := s.Scan()
	if err != nil {
		t.Fatal(err)
	}
	if m.Git == nil || len(m.Git.Commits) != 2 {
		t.Fatalf("expected worktree + 1 recent commit, got %+v", m.Git)
	}
	wt, c := m.Git.Commits[0], m.Git.Commits[1]
	if !wt.Worktree || len(wt.Changes) != 1 || !wt.Changes[0].New || wt.Changes[0].Component != "api:internal/auth" {
		t.Errorf("worktree = %+v", wt)
	}
	if c.Agent != "Claude" || c.Subject != "Add auth" {
		t.Errorf("commit = %+v", c)
	}

	var week *model.Baseline
	for i := range m.Baselines {
		if m.Baselines[i].Window == "7d" {
			week = &m.Baselines[i]
		}
	}
	if week == nil || week.Rev == "" {
		t.Fatalf("missing 7d baseline: %+v", m.Baselines)
	}
	for _, id := range week.Components {
		if id == "api:internal/auth" {
			t.Errorf("auth should be new since the 7d baseline")
		}
	}
	for _, r := range week.Relations {
		if r.From == "api:cmd/api" && r.To == "api:internal/auth" {
			t.Errorf("cmd → auth should be new since the 7d baseline")
		}
	}
	if !hasRelation(m, "api:cmd/api", "api:internal/auth") {
		t.Errorf("current model lacks cmd → auth")
	}
}

func scanRepo(t *testing.T, root string) *model.Model {
	t.Helper()
	s, err := New(root, 90)
	if err != nil {
		t.Fatal(err)
	}
	m, err := s.Scan()
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestScanSkipsSymlinkedSources(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	write(t, outside, map[string]string{"secret.go": "package secret\n"})
	write(t, root, map[string]string{"go.mod": "module example.com/a\n", "main.go": "package main\n"})
	if err := os.Symlink(filepath.Join(outside, "secret.go"), filepath.Join(root, "link.go")); err != nil {
		t.Skip(err)
	}
	if m := scanRepo(t, root); m.Totals.Files != 1 {
		t.Errorf("files = %d, want only main.go", m.Totals.Files)
	}
}

func TestQuietRepositoryHasEmptyCommitList(t *testing.T) {
	root := t.TempDir()
	git(t, root, "init", "-q", "-b", "main")
	write(t, root, map[string]string{"app.py": "pass\n"})
	git(t, root, "add", "-A")
	gitAt(t, root, "2020-01-01T00:00:00", "commit", "-q", "-m", "initial")
	m := scanRepo(t, root)
	if m.Git == nil || m.Git.Head == "" || m.Git.Commits == nil || len(m.Git.Commits) != 0 {
		t.Fatalf("want Git metadata with commits encoded as [], got %+v", m.Git)
	}
}

func TestNewRepositoryKeepsItsBranchBeforeFirstCommit(t *testing.T) {
	root := t.TempDir()
	git(t, root, "init", "-q", "-b", "trunk")
	m := scanRepo(t, root)
	if m.Git == nil || m.Git.Branch != "trunk" || m.Git.Head != "" {
		t.Fatalf("want unborn trunk branch, got %+v", m.Git)
	}
}

func TestUntrackedSourceLinksAreExcludedFromActivity(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	git(t, root, "init", "-q", "-b", "main")
	write(t, outside, map[string]string{"other.py": "pass\n"})
	if err := os.Symlink(filepath.Join(outside, "other.py"), filepath.Join(root, "link.py")); err != nil {
		t.Skip(err)
	}
	write(t, root, map[string]string{"real.py": "x = 1\ny = 2"})
	m := scanRepo(t, root)
	if m.Git == nil || len(m.Git.Commits) != 1 {
		t.Fatalf("want worktree before first commit, got %+v", m.Git)
	}
	changes := m.Git.Commits[0].Changes
	if len(changes) != 1 || changes[0].Path != "real.py" || changes[0].Added != 2 {
		t.Fatalf("want only real.py, got %+v", changes)
	}
}

func TestWorktreeUsesOnlyRegularSourcesAndPreservesDeletions(t *testing.T) {
	root := t.TempDir()
	git(t, root, "init", "-q", "-b", "main")
	write(t, root, map[string]string{"gone.py": "pass\n"})
	git(t, root, "add", "-A")
	git(t, root, "commit", "-q", "-m", "initial")
	git(t, root, "rm", "-q", "gone.py")
	if err := os.Symlink("missing", filepath.Join(root, "link.py")); err != nil {
		t.Skip(err)
	}
	git(t, root, "add", "link.py")
	write(t, root, map[string]string{"new.py": "# header\n\npass"})
	m := scanRepo(t, root)
	if m.Git == nil || len(m.Git.Commits) == 0 || !m.Git.Commits[0].Worktree {
		t.Fatalf("want worktree changes, got %+v", m.Git)
	}
	changes := m.Git.Commits[0].Changes
	if len(changes) != 2 || changes[0].Path != "gone.py" || changes[0].Deleted != 1 ||
		changes[1].Path != "new.py" || changes[1].Added != 3 || m.Totals.LOC != 1 {
		t.Fatalf("want the deletion and all three physical lines of new.py, got %+v", changes)
	}
}

func TestActivityKeepsNonASCIIPaths(t *testing.T) {
	root := t.TempDir()
	write(t, root, map[string]string{"año/niño.py": "x = 1\n"})
	git(t, root, "init", "-q", "-b", "main")
	git(t, root, "add", "-A")
	git(t, root, "commit", "-q", "-m", "initial")
	write(t, root, map[string]string{"año/niño.py": "x = 1\ny = 2\n"})
	m := scanRepo(t, root)
	if m.Git == nil || len(m.Git.Commits) != 2 {
		t.Fatalf("want worktree + commit, got %+v", m.Git)
	}
	for _, c := range m.Git.Commits {
		if len(c.Changes) != 1 || c.Changes[0].Path != "año/niño.py" || c.Changes[0].Component == "" {
			t.Errorf("%s changes = %+v", c.Hash, c.Changes)
		}
	}
	if !m.Git.Commits[1].Changes[0].New {
		t.Error("the initial commit should mark the file as new")
	}
}

// A rebase keeps author dates, but activity and baselines must agree on when
// a change landed.
func TestActivityDatesCommitsByWhenTheyLanded(t *testing.T) {
	root := t.TempDir()
	write(t, root, map[string]string{"a.py": "x = 1\n"})
	git(t, root, "init", "-q", "-b", "main")
	git(t, root, "add", "-A")
	git(t, root, "commit", "-q", "-m", "rebased", "--date=2020-01-01T00:00:00")
	m := scanRepo(t, root)
	if len(m.Git.Commits) != 1 || time.Since(m.Git.Commits[0].Time) > time.Hour {
		t.Errorf("commit should carry its committer date: %+v", m.Git.Commits)
	}
}

func TestMostSpecificTSPathAliasWins(t *testing.T) {
	root := t.TempDir()
	write(t, root, map[string]string{
		"package.json":     `{"name": "web"}`,
		"tsconfig.json":    `{"compilerOptions": {"baseUrl": ".", "paths": {"@/*": ["src/*"], "@/ui/*": ["design/*"]}}}`,
		"app/main.ts":      "import { b } from '@/ui/button';\n",
		"src/ui/button.ts": "export const b = 1;\n",
		"design/button.ts": "export const b = 2;\n",
	})
	for range 20 { // map iteration order must not matter
		m := scanRepo(t, root)
		if !hasRelation(m, "web:app", "web:design") || hasRelation(m, "web:app", "web:src/ui") {
			t.Fatalf("want app → design, got %+v", m.Relations)
		}
	}
}

func TestSvelteAndVueFilesArePartOfTheMap(t *testing.T) {
	root := t.TempDir()
	write(t, root, map[string]string{
		"package.json":          `{"name": "web", "dependencies": {"svelte": "5"}}`,
		"src/routes/P.svelte":   "<script lang=\"ts\">\n  import { get } from '../lib/api';\n</script>\n\n<!-- a\n  comment -->\n<h1>{get()}</h1>\n",
		"src/widgets/W.vue":     "<script setup>\nimport P from '../routes/P.svelte'\n</script>\n<template><P /></template>\n",
		"src/lib/api.ts":        "export const get = () => 1;\n",
		"src/lib/api.svelte.ts": "export const s = 1;\n",
	})
	m := scanRepo(t, root)
	if !hasRelation(m, "web:src/routes", "web:src/lib") || !hasRelation(m, "web:src/widgets", "web:src/routes") {
		t.Errorf("relations = %+v", m.Relations)
	}
	if got := m.Totals.Languages; got["svelte"] != 4 || got["vue"] != 4 {
		t.Errorf("languages = %v, want 4 svelte and 4 vue lines", got)
	}
	if got := m.Containers[0].Technology; got != "Svelte" {
		t.Errorf("technology = %q, want no repeated name", got)
	}
}

func TestGenericSQLClientResolvesToTheOnlyEngine(t *testing.T) {
	root := t.TempDir()
	write(t, root, map[string]string{
		"go.mod":      "module example.com/a\n\nrequire modernc.org/sqlite v1.0.0\n",
		"db/open.go":  "package db\n\nimport (\n\t\"database/sql\"\n\t_ \"modernc.org/sqlite\"\n)\n\nvar DB *sql.DB\n",
		"api/list.go": "package api\n\nimport \"database/sql\"\n\nvar q *sql.Rows\n",
	})
	m := scanRepo(t, root)
	if len(m.Externals) != 1 || m.Externals[0].ID != "ext:sqlite" {
		t.Fatalf("externals = %+v, want only SQLite", m.Externals)
	}
	if !hasRelation(m, "a:api", "ext:sqlite") || hasRelation(m, "a:api", "ext:sql") {
		t.Errorf("relations = %+v", m.Relations)
	}
}

func TestRescanFollowsChangesAndForgetsOldState(t *testing.T) {
	root := t.TempDir()
	write(t, root, map[string]string{"go.mod": "module example.com/a\n", "a/a.go": "package a\n", "b/b.go": "package b\n"})
	git(t, root, "init", "-q", "-b", "main")
	git(t, root, "add", "-A")
	gitAt(t, root, "2020-01-01T00:00:00", "commit", "-q", "-m", "initial")
	s, err := New(root, 90)
	if err != nil {
		t.Fatal(err)
	}
	for i := range 5 {
		write(t, root, map[string]string{"a/a.go": fmt.Sprintf("package a\n\nconst N = %d\n", i)})
		git(t, root, "commit", "-qam", "edit")
		if _, err := s.Scan(); err != nil {
			t.Fatal(err)
		}
	}
	// Only HEAD and the revision before the windows remain relevant.
	if len(s.structure) != 2 || len(s.blobs) > 3 {
		t.Errorf("retained %d structures and %d blobs", len(s.structure), len(s.blobs))
	}
	if err := os.Remove(filepath.Join(root, "b/b.go")); err != nil {
		t.Fatal(err)
	}
	m, err := s.Scan()
	if err != nil {
		t.Fatal(err)
	}
	if m.Totals.Files != 1 || s.cache["b/b.go"] != nil {
		t.Errorf("files = %d after a deletion; cache = %v", m.Totals.Files, s.cache)
	}
}

func TestRelationsTellTestImportsApart(t *testing.T) {
	root := t.TempDir()
	write(t, root, map[string]string{
		"go.mod":      "module example.com/a\n",
		"x/x.go":      "package x\n\nimport _ \"example.com/a/y\"\n",
		"x/x_test.go": "package x\n\nimport _ \"example.com/a/y\"\n",
		"y/y.go":      "package y\n",
		"y/y_test.go": "package y_test\n\nimport _ \"example.com/a/x\"\n",
	})
	m := scanRepo(t, root)
	want := []model.Relation{{From: "a:x", To: "a:y", Weight: 2, Tests: 1}, {From: "a:y", To: "a:x", Weight: 1, Tests: 1}}
	if !slices.Equal(m.Relations, want) {
		t.Errorf("relations = %+v, want %+v", m.Relations, want)
	}
}
