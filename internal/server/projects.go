package server

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/jmlero/app-carta/internal/scan"
)

// Projects serves immediate child directories of a configured parent. The
// request's project parameter selects the repository, so browser tabs can
// inspect different projects independently.
type Projects struct {
	Root      string
	days      int
	rootInfo  os.FileInfo
	comparing chan struct{}

	mu         sync.Mutex
	lastName   string
	lastInfo   os.FileInfo
	lastServer *Server
}

type project struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func NewProjects(root string, days int) (*Projects, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	abs, err = filepath.EvalSymlinks(abs)
	if err != nil {
		return nil, fmt.Errorf("%s is not an accessible directory: %w", root, err)
	}
	info, err := os.Stat(abs)
	if err != nil || !info.IsDir() {
		return nil, fmt.Errorf("%s is not a directory", root)
	}
	return &Projects{Root: abs, days: days, rootInfo: info, comparing: make(chan struct{}, 1)}, nil
}

func (p *Projects) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.Handle("/", viewer())
	mux.HandleFunc("/api/projects", p.handleProjects)
	for _, endpoint := range []string{"/api/model", "/api/versions", "/api/compare"} {
		mux.HandleFunc(endpoint, p.handleProject)
	}
	return mux
}

func (p *Projects) discover() ([]project, error) {
	// Refuse a replaced parent directory, including a new symlink, rather
	// than following it outside the configured projects mount.
	info, err := os.Lstat(p.Root)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() || !os.SameFile(p.rootInfo, info) {
		return nil, fmt.Errorf("projects directory has been replaced")
	}
	entries, err := os.ReadDir(p.Root) // ReadDir sorts by filename.
	if err != nil {
		return nil, err
	}
	projects := []project{}
	for _, entry := range entries {
		if entry.IsDir() && validProjectID(entry.Name()) {
			projects = append(projects, project{ID: entry.Name(), Name: entry.Name()})
		}
	}
	return projects, nil
}

func validProjectID(id string) bool {
	return id != "" && len(id) <= 255 && !strings.HasPrefix(id, ".") &&
		!strings.ContainsAny(id, `/\`) &&
		strings.IndexFunc(id, func(r rune) bool { return r < 32 || r == 127 }) < 0
}

func writeProjects(w http.ResponseWriter, r *http.Request, projects []project, multi bool) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		http.Error(w, "Use GET to list projects.", http.StatusMethodNotAllowed)
		return
	}
	if projects == nil {
		projects = []project{}
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(struct {
		Projects     []project `json:"projects"`
		MultiProject bool      `json:"multiProject"`
	}{projects, multi})
}

func (p *Projects) handleProjects(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeProjects(w, r, nil, true)
		return
	}
	projects, err := p.discover()
	if err != nil {
		p.projectError(w, err)
		return
	}
	writeProjects(w, r, projects, true)
}

func (p *Projects) handleProject(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		http.Error(w, "Use GET to read a project.", http.StatusMethodNotAllowed)
		return
	}
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(q["project"]) > 1 || (len(q["project"]) == 1 && !validProjectID(q.Get("project"))) {
		http.Error(w, "Choose one project from the project list.", http.StatusBadRequest)
		return
	}
	projects, err := p.discover()
	if err != nil {
		p.projectError(w, err)
		return
	}
	if len(projects) == 0 && len(q["project"]) == 0 {
		http.Error(w, "No projects found. Mount a directory containing your projects.", http.StatusNotFound)
		return
	}
	id := q.Get("project")
	if len(q["project"]) == 0 {
		id = projects[0].ID
	}
	found := false
	for _, project := range projects {
		if project.ID == id {
			found = true
			break
		}
	}
	if !found {
		http.Error(w, "Project not found. Choose a project from the project list.", http.StatusNotFound)
		return
	}
	path := filepath.Join(p.Root, id)
	info, err := os.Lstat(path)
	if err != nil || !info.IsDir() {
		http.Error(w, "Project not found. Choose a project from the project list.", http.StatusNotFound)
		return
	}
	s, err := p.projectServer(id, path, info)
	if err != nil {
		p.projectError(w, err)
		return
	}
	switch r.URL.Path {
	case "/api/model":
		s.handleModel(w, r)
	case "/api/versions":
		s.handleVersions(w, r)
	case "/api/compare":
		// Bound comparison memory across projects, even when switching has
		// replaced the last cached Server and its own comparison semaphore.
		select {
		case p.comparing <- struct{}{}:
			defer func() { <-p.comparing }()
		default:
			http.Error(w, "A comparison is already loading. Try again shortly.", http.StatusTooManyRequests)
			return
		}
		s.handleCompare(w, r)
	}
}

func (p *Projects) projectServer(id, path string, info os.FileInfo) (*Server, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.lastServer != nil && p.lastName == id && os.SameFile(p.lastInfo, info) {
		return p.lastServer, nil
	}
	scanner, err := scan.New(path, p.days)
	if err != nil {
		return nil, err
	}
	// Retain only the most recently used scanner, so visiting many projects
	// does not accumulate per-file and Git history caches indefinitely.
	s := New(scanner)
	p.lastName, p.lastInfo, p.lastServer = id, info, s
	return s, nil
}

func (p *Projects) projectError(w http.ResponseWriter, err error) {
	log.Printf("projects directory: %v", err)
	http.Error(w, "Could not read the projects directory.", http.StatusInternalServerError)
}
