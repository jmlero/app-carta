package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jmlero/app-carta/internal/model"
	"github.com/jmlero/app-carta/internal/scan"
)

func TestUnchangedRepositoryKeepsETag(t *testing.T) {
	dir := t.TempDir()
	for _, args := range [][]string{{"init", "-q"}, {"config", "user.name", "Test"}, {"config", "user.email", "test@example.com"}} {
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git: %v: %s", err, out)
		}
	}
	path := filepath.Join(dir, "main.go")
	if err := os.WriteFile(path, []byte("package main\nfunc main() {}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	scanner, err := scan.New(dir, 90)
	if err != nil {
		t.Fatal(err)
	}
	s := New(scanner)
	body, first, err := s.current()
	if err != nil {
		t.Fatal(err)
	}
	s.lastAt = time.Time{} // Force another scan without waiting for the poll interval.
	_, second, err := s.current()
	if err != nil {
		t.Fatal(err)
	}
	if first != second {
		t.Fatal("an unchanged repository must not cause the viewer to rebuild its controls")
	}
	var m model.Model
	if err := json.Unmarshal(body, &m); err != nil || m.GeneratedAt.IsZero() || m.Git.Since.IsZero() {
		t.Fatalf("response lost scan timestamps: %v", err)
	}
	if err := os.WriteFile(path, []byte("package main\nfunc main() {\n println(1)\n}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	s.lastAt = time.Time{}
	_, changed, err := s.current()
	if err != nil || changed == first {
		t.Fatalf("source edits must update the viewer: %v", err)
	}
}

func TestStandaloneViewerIsSelfContained(t *testing.T) {
	m := &model.Model{Root: "/private/local/repo", System: model.System{Name: "demo </script><script>alert(1)</script>"}}
	page, err := StandaloneHTML(m)
	if err != nil {
		t.Fatal(err)
	}
	s := string(page)
	for _, unwanted := range []string{`src="app.js"`, `href="style.css"`, m.Root, m.System.Name} {
		if strings.Contains(s, unwanted) {
			t.Errorf("standalone viewer contains external or unsafe content: %q", unwanted)
		}
	}
	for _, required := range []string{`id="search-dialog"`, "function searchElements(", "window.CARTA_MODEL =", "--page:"} {
		if !strings.Contains(s, required) {
			t.Errorf("standalone viewer is missing %q", required)
		}
	}
}

func TestVersionAPIComparesGitSnapshotsAndValidatesRequests(t *testing.T) {
	dir := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.com", "GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@example.com")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git: %v: %s", err, out)
		}
	}
	git("init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n"), 0600); err != nil {
		t.Fatal(err)
	}
	git("add", "-A")
	git("commit", "-q", "-m", "First")
	git("tag", "v1")
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\nfunc main() {}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	git("add", "-A")
	git("commit", "-q", "-m", "Second")
	scanner, _ := scan.New(dir, 90)
	s := New(scanner)
	h := s.Handler()
	request := func(method, url string) *httptest.ResponseRecorder {
		t.Helper()
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(method, url, nil))
		return w
	}
	v := request("GET", "/api/versions")
	var versions model.Versions
	if v.Code != http.StatusOK || json.Unmarshal(v.Body.Bytes(), &versions) != nil || len(versions.Commits) != 2 {
		t.Fatalf("version suggestions: %d %s", v.Code, v.Body)
	}
	w := request("GET", "/api/compare?from=v1&to=main")
	var comparison model.Comparison
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &comparison) != nil {
		t.Fatalf("comparison: %d %s", w.Code, w.Body)
	}
	if comparison.From.Model.Totals.LOC != 1 || comparison.To.Model.Totals.LOC != 2 || len(comparison.Files) != 1 || comparison.Files[0].Status != "modified" {
		t.Fatalf("wrong comparison: %+v", comparison)
	}
	for _, url := range []string{"/api/compare", "/api/compare?from=missing&to=HEAD", "/api/compare?from=--help&to=HEAD", "/api/compare?from=v1&from=main&to=HEAD"} {
		if w := request("GET", url); w.Code != http.StatusBadRequest {
			t.Errorf("%s: status %d", url, w.Code)
		}
	}
	if w := request("POST", "/api/compare?from=v1&to=main"); w.Code != http.StatusMethodNotAllowed {
		t.Errorf("mutation method: %d", w.Code)
	}
	s.comparing <- struct{}{}
	if w := request("GET", "/api/compare?from=v1&to=main"); w.Code != http.StatusTooManyRequests {
		t.Errorf("concurrent comparison was not bounded: %d", w.Code)
	}
	<-s.comparing
	w = request("GET", "/api/model")
	var live model.Model
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &live) != nil || live.Totals.LOC != 2 {
		t.Fatalf("live model no longer works after comparison: %d %s", w.Code, w.Body)
	}
}

func TestVersionAPIReportsProjectsWithoutGitHistory(t *testing.T) {
	scanner, _ := scan.New(t.TempDir(), 90)
	w := httptest.NewRecorder()
	New(scanner).Handler().ServeHTTP(w, httptest.NewRequest("GET", "/api/versions", nil))
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "no local Git commits") {
		t.Fatalf("expected a useful unavailable-history error: %d %s", w.Code, w.Body)
	}
}
