// Package server serves the embedded web viewer and the live model.
package server

import (
	"bytes"
	"crypto/sha1"
	"embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/jmlero/app-carta/internal/model"
	"github.com/jmlero/app-carta/internal/scan"
)

//go:embed web
var webFS embed.FS

const minRescan = 2 * time.Second

type Server struct {
	scanner *scan.Scanner

	mu     sync.Mutex
	body   []byte
	etag   string
	lastAt time.Time
}

func New(s *scan.Scanner) *Server { return &Server{scanner: s} }

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	static, _ := fs.Sub(webFS, "web")
	if dir := os.Getenv("CARTA_WEB_DIR"); dir != "" {
		static = os.DirFS(dir) // live-edit the viewer during development
	}
	mux.Handle("/", http.FileServer(http.FS(static)))
	mux.HandleFunc("/api/model", s.handleModel)
	return mux
}

func (s *Server) handleModel(w http.ResponseWriter, r *http.Request) {
	body, etag, err := s.current()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("ETag", etag)
	w.Header().Set("Cache-Control", "no-cache")
	if r.Header.Get("If-None-Match") == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Write(body)
}

// current rescans at most every minRescan and returns the model with an
// ETag that only changes when the content does.
func (s *Server) current() ([]byte, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.body != nil && time.Since(s.lastAt) < minRescan {
		return s.body, s.etag, nil
	}
	start := time.Now()
	m, err := s.scanner.Scan()
	if err != nil {
		return nil, "", err
	}
	generated := m.GeneratedAt
	m.GeneratedAt = time.Time{}
	// The history cutoff moves with every scan. Only its day affects the
	// chart; sub-day changes must not reset the viewer's focus and controls.
	var since time.Time
	if m.Git != nil {
		since = m.Git.Since
		m.Git.Since = since.Truncate(24 * time.Hour)
	}
	stable, _ := json.Marshal(m)
	if m.Git != nil {
		m.Git.Since = since
	}
	sum := sha1.Sum(stable)
	etag := `"` + hex.EncodeToString(sum[:8]) + `"`
	if etag != s.etag {
		m.GeneratedAt = generated
		s.body, _ = json.Marshal(m)
		if s.etag != "" {
			log.Printf("model changed (scan %s)", time.Since(start).Round(time.Millisecond))
		}
		s.etag = etag
	}
	s.lastAt = time.Now()
	return s.body, s.etag, nil
}

// StandaloneHTML returns the viewer as one self-contained HTML file with the
// model embedded, for sharing without a server.
func StandaloneHTML(m *model.Model) ([]byte, error) {
	read := func(name string) string {
		b, _ := webFS.ReadFile("web/" + name)
		return string(b)
	}
	shared := *m
	shared.Root = "" // a shared file should not reveal local paths
	data, err := json.Marshal(&shared)
	if err != nil {
		return nil, err
	}
	// Keep "</script>" inside JSON strings from closing the tag.
	data = bytes.ReplaceAll(data, []byte("</"), []byte(`<\/`))
	page := read("index.html")
	page = strings.Replace(page, `<link rel="stylesheet" href="style.css">`, "<style>\n"+read("style.css")+"\n</style>", 1)
	page = strings.Replace(page, `<script type="module" src="app.js"></script>`,
		fmt.Sprintf("<script>window.CARTA_MODEL = %s;</script>\n<script type=\"module\">\n%s\n</script>", data, read("app.js")), 1)
	return []byte(page), nil
}
