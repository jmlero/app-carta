package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/jmlero/app-carta/internal/model"
	"github.com/jmlero/app-carta/internal/scan"
)

func projectRequest(h http.Handler, target string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, target, nil))
	return w
}

func makeProject(t *testing.T, root, name, source string) string {
	t.Helper()
	dir := filepath.Join(root, name)
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestProjectsDiscoverOnlyVisibleRealChildDirectories(t *testing.T) {
	root := t.TempDir()
	makeProject(t, root, "zeta", "package main\n")
	makeProject(t, root, "alpha", "package main\n")
	makeProject(t, root, ".hidden", "package main\n")
	if err := os.WriteFile(filepath.Join(root, "file"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), filepath.Join(root, "linked")); err != nil {
		t.Fatal(err)
	}
	p, err := NewProjects(root, 90)
	if err != nil {
		t.Fatal(err)
	}
	w := projectRequest(p.Handler(), "/api/projects")
	var result struct {
		Projects     []struct{ ID, Name string }
		MultiProject bool
	}
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &result) != nil || !result.MultiProject || len(result.Projects) != 2 {
		t.Fatalf("project listing: %d %s", w.Code, w.Body)
	}
	for i, want := range []string{"alpha", "zeta"} {
		if result.Projects[i].ID != want || result.Projects[i].Name != want {
			t.Errorf("project %d: %+v, want %q", i, result.Projects[i], want)
		}
	}
	makeProject(t, root, "new project", "package main\n")
	if w := projectRequest(p.Handler(), "/api/projects"); !strings.Contains(w.Body.String(), "new project") {
		t.Fatalf("new directories should appear without restarting: %s", w.Body)
	}
	if w := projectRequest(p.Handler(), "/"); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "<html") {
		t.Fatalf("viewer: %d %s", w.Code, w.Body)
	}
}

func TestProjectsSelectModelsWithoutSharingBrowserState(t *testing.T) {
	root := t.TempDir()
	makeProject(t, root, "alpha", "package main\n")
	makeProject(t, root, "beta", "package main\nfunc main() {}\n")
	p, err := NewProjects(root, 90)
	if err != nil {
		t.Fatal(err)
	}
	h := p.Handler()
	for _, tc := range []struct {
		target, name string
		loc          int
	}{
		{"/api/model", "alpha", 1},
		{"/api/model?project=beta", "beta", 2},
		{"/api/model?project=alpha", "alpha", 1},
		{"/api/model", "alpha", 1},
	} {
		w := projectRequest(h, tc.target)
		var m model.Model
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &m) != nil || m.System.Name != tc.name || m.Totals.LOC != tc.loc {
			t.Fatalf("%s: %d %s", tc.target, w.Code, w.Body)
		}
	}
	alpha := projectRequest(h, "/api/model?project=alpha")
	beta := projectRequest(h, "/api/model?project=beta")
	if alpha.Header().Get("ETag") == beta.Header().Get("ETag") {
		t.Fatal("different projects must have independent model ETags")
	}
	for _, tc := range []struct {
		etag string
		want int
	}{
		{alpha.Header().Get("ETag"), http.StatusOK},
		{beta.Header().Get("ETag"), http.StatusNotModified},
	} {
		r := httptest.NewRequest(http.MethodGet, "/api/model?project=beta", nil)
		r.Header.Set("If-None-Match", tc.etag)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != tc.want {
			t.Errorf("conditional beta request: %d, want %d", w.Code, tc.want)
		}
	}
}

func TestProjectsRejectInvalidSelectorsOnEveryAPI(t *testing.T) {
	root := t.TempDir()
	makeProject(t, root, "alpha", "package main\n")
	makeProject(t, root, ".hidden", "package main\n")
	if err := os.Symlink(t.TempDir(), filepath.Join(root, "linked")); err != nil {
		t.Fatal(err)
	}
	p, err := NewProjects(root, 90)
	if err != nil {
		t.Fatal(err)
	}
	for _, endpoint := range []string{"/api/model", "/api/versions", "/api/compare"} {
		for _, id := range []string{"", ".", "..", "../outside", "/tmp", "alpha/nested", `alpha\nested`, ".hidden", "\x00", strings.Repeat("x", 256)} {
			w := projectRequest(p.Handler(), endpoint+"?project="+url.QueryEscape(id))
			if w.Code != http.StatusBadRequest {
				t.Errorf("%s project %q: %d %s", endpoint, id, w.Code, w.Body)
			}
		}
		for _, query := range []string{"project=alpha&project=alpha", "project=alpha&project=linked", "project=%zz"} {
			if w := projectRequest(p.Handler(), endpoint+"?"+query); w.Code != http.StatusBadRequest {
				t.Errorf("%s?%s: %d %s", endpoint, query, w.Code, w.Body)
			}
		}
		for _, id := range []string{"linked", "missing"} {
			if w := projectRequest(p.Handler(), endpoint+"?project="+id); w.Code != http.StatusNotFound {
				t.Errorf("%s project %q: %d %s", endpoint, id, w.Code, w.Body)
			}
		}
	}
}

func TestProjectsHandleEmptyParentAndSingleProjectMode(t *testing.T) {
	root := t.TempDir()
	p, err := NewProjects(root, 90)
	if err != nil {
		t.Fatal(err)
	}
	if w := projectRequest(p.Handler(), "/api/projects"); w.Code != http.StatusOK || strings.TrimSpace(w.Body.String()) != `{"projects":[],"multiProject":true}` {
		t.Fatalf("empty listing: %d %s", w.Code, w.Body)
	}
	if w := projectRequest(p.Handler(), "/api/model"); w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), "No projects found") {
		t.Fatalf("empty parent: %d %s", w.Code, w.Body)
	}
	scanner, err := scan.New(root, 90)
	if err != nil {
		t.Fatal(err)
	}
	if w := projectRequest(New(scanner).Handler(), "/api/projects"); w.Code != http.StatusOK || strings.TrimSpace(w.Body.String()) != `{"projects":[],"multiProject":false}` {
		t.Fatalf("single-project listing: %d %s", w.Code, w.Body)
	}
}

func TestNewProjectsRequiresDirectory(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "file")
	if err := os.WriteFile(file, nil, 0600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{file, filepath.Join(root, "missing")} {
		if _, err := NewProjects(path, 90); err == nil {
			t.Errorf("expected invalid parent %q to fail", path)
		}
	}
}

func TestProjectsRevalidateCachedDirectoriesBeforeServing(t *testing.T) {
	root := t.TempDir()
	dir := makeProject(t, root, "alpha", "package main\n")
	p, err := NewProjects(root, 90)
	if err != nil {
		t.Fatal(err)
	}
	h := p.Handler()
	if w := projectRequest(h, "/api/model?project=alpha"); w.Code != http.StatusOK {
		t.Fatalf("initial project: %d %s", w.Code, w.Body)
	}
	if err := os.Rename(dir, filepath.Join(root, ".old-alpha")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), dir); err != nil {
		t.Fatal(err)
	}
	if w := projectRequest(h, "/api/model?project=alpha"); w.Code != http.StatusNotFound {
		t.Fatalf("a symlink must not reuse a previously cached model: %d %s", w.Code, w.Body)
	}
}

func TestProjectsRejectReplacementOfConfiguredParent(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "projects")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	p, err := NewProjects(root, 90)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(root, filepath.Join(parent, "old-projects")); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	makeProject(t, outside, "outside", "package main\n")
	if err := os.Symlink(outside, root); err != nil {
		t.Fatal(err)
	}
	for _, endpoint := range []string{"/api/projects", "/api/model"} {
		if w := projectRequest(p.Handler(), endpoint); w.Code != http.StatusInternalServerError || strings.Contains(w.Body.String(), outside) {
			t.Fatalf("replaced parent %s: %d %s", endpoint, w.Code, w.Body)
		}
	}
}

func TestProjectAPIsRejectMutationMethods(t *testing.T) {
	p, err := NewProjects(t.TempDir(), 90)
	if err != nil {
		t.Fatal(err)
	}
	for _, endpoint := range []string{"/api/projects", "/api/model", "/api/versions", "/api/compare"} {
		w := httptest.NewRecorder()
		p.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodPost, endpoint, nil))
		if w.Code != http.StatusMethodNotAllowed || w.Header().Get("Allow") != "GET" {
			t.Errorf("%s: %d %s", endpoint, w.Code, w.Body)
		}
	}
}

func TestSwitchingProjectsDoesNotBypassComparisonLimit(t *testing.T) {
	root := t.TempDir()
	makeProject(t, root, "alpha", "package main\n")
	makeProject(t, root, "beta", "package main\n")
	p, err := NewProjects(root, 90)
	if err != nil {
		t.Fatal(err)
	}
	h := p.Handler()
	if w := projectRequest(h, "/api/model?project=alpha"); w.Code != http.StatusOK {
		t.Fatalf("initial project: %d %s", w.Code, w.Body)
	}
	p.comparing <- struct{}{} // A history comparison is already in progress.
	defer func() { <-p.comparing }()
	if w := projectRequest(h, "/api/model?project=beta"); w.Code != http.StatusOK {
		t.Fatalf("switching projects while comparing: %d %s", w.Code, w.Body)
	}
	for _, name := range []string{"alpha", "beta"} {
		if w := projectRequest(h, "/api/compare?project="+name+"&from=HEAD&to=HEAD"); w.Code != http.StatusTooManyRequests {
			t.Errorf("%s comparison after switching: %d %s", name, w.Code, w.Body)
		}
	}
}

func TestProjectsScopeGitVersionsAndComparisons(t *testing.T) {
	root := t.TempDir()
	for _, tc := range []struct{ name, first, second string }{
		{"alpha", "package main\n", "package main\nfunc main() {}\n"},
		{"beta", "package main\nfunc one() {}\n", "package main\nfunc one() {}\nfunc two() {}\n"},
	} {
		dir := makeProject(t, root, tc.name, tc.first)
		git := func(args ...string) {
			t.Helper()
			cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
			cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.com", "GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@example.com")
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("git: %v: %s", err, out)
			}
		}
		git("init", "-q", "-b", "main")
		git("add", "-A")
		git("commit", "-q", "-m", tc.name+" first")
		git("tag", "v1")
		if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte(tc.second), 0600); err != nil {
			t.Fatal(err)
		}
		git("add", "-A")
		git("commit", "-q", "-m", tc.name+" second")
	}
	p, err := NewProjects(root, 90)
	if err != nil {
		t.Fatal(err)
	}
	for i, name := range []string{"alpha", "beta"} {
		w := projectRequest(p.Handler(), "/api/versions?project="+name)
		var versions model.Versions
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &versions) != nil || len(versions.Commits) != 2 || versions.Commits[0].Subject != name+" second" {
			t.Fatalf("%s versions: %d %s", name, w.Code, w.Body)
		}
		w = projectRequest(p.Handler(), "/api/compare?project="+name+"&from=v1&to=main")
		var comparison model.Comparison
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &comparison) != nil || comparison.From.Model.System.Name != name || comparison.From.Model.Totals.LOC != i+1 || comparison.To.Model.Totals.LOC != i+2 {
			t.Fatalf("%s comparison: %d %s", name, w.Code, w.Body)
		}
	}
}

func TestConcurrentProjectRequestsRemainIndependent(t *testing.T) {
	root := t.TempDir()
	makeProject(t, root, "alpha", "package main\n")
	makeProject(t, root, "beta", "package main\nfunc main() {}\n")
	p, err := NewProjects(root, 90)
	if err != nil {
		t.Fatal(err)
	}
	h := p.Handler()
	var group sync.WaitGroup
	errors := make(chan string, 20)
	for i := 0; i < 20; i++ {
		name := []string{"alpha", "beta"}[i%2]
		group.Add(1)
		go func() {
			defer group.Done()
			w := projectRequest(h, "/api/model?project="+name)
			var m model.Model
			if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &m) != nil || m.System.Name != name {
				errors <- fmt.Sprintf("%s: %d %s", name, w.Code, w.Body)
			}
		}()
	}
	group.Wait()
	close(errors)
	for err := range errors {
		t.Error(err)
	}
}
