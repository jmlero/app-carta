package scan

import (
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"testing"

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
