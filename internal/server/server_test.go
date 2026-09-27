package server

import (
	"encoding/json"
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
