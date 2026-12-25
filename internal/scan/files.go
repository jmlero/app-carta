package scan

import (
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

var ignoredDirs = setOf("node_modules", "vendor", ".git", "dist", "build", "out", ".next", ".nuxt", ".svelte-kit",
	"coverage", "target", ".venv", "venv", "env", "__pycache__", ".mypy_cache", ".pytest_cache", ".tox", ".turbo",
	".cache", ".carta", "site-packages", ".idea", ".vscode", "generated", "__generated__")

// ignored reports whether a repo-relative path lives in a directory that
// never holds hand-written source (dependencies, build output, caches).
func ignored(p string) bool {
	for _, seg := range strings.Split(path.Dir(p), "/") {
		if ignoredDirs[seg] {
			return true
		}
	}
	return false
}

func isGitRepo(root string) bool {
	return exec.Command("git", "-C", root, "rev-parse", "--is-inside-work-tree").Run() == nil
}

// listFiles returns repo-relative, slash-separated paths of candidate files
// (source files and manifests), and whether root is in a git work tree.
// Inside git it honours .gitignore.
func listFiles(root string) (paths []string, inGit bool, err error) {
	var all []string
	out, err := exec.Command("git", "-C", root, "ls-files", "-z", "--cached", "--others", "--exclude-standard").Output()
	switch {
	case err == nil:
		inGit = true
		all = strings.Split(string(out), "\x00")
	case isGitRepo(root):
		return nil, true, err
	default:
		err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if d.IsDir() {
				if p != root && (ignoredDirs[d.Name()] || strings.HasPrefix(d.Name(), ".")) {
					return filepath.SkipDir
				}
				return nil
			}
			rel, _ := filepath.Rel(root, p)
			all = append(all, filepath.ToSlash(rel))
			return nil
		})
		if err != nil {
			return nil, false, err
		}
	}
	seen := map[string]bool{}
	for _, p := range all {
		if p == "" || seen[p] || !relevant(p) {
			continue
		}
		seen[p] = true
		paths = append(paths, p)
	}
	return paths, inGit, nil
}

// relevant reports whether a file takes part in the model: hand-written
// source, or a manifest that describes it.
func relevant(p string) bool {
	return (languageOf(p) != "" || isManifest(p)) && !ignored(p)
}

func isManifest(p string) bool {
	base := path.Base(p)
	return manifestFiles[base] != "" || base == "tsconfig.json"
}

// parallel calls do(0) … do(n-1) on all CPUs and waits for them.
func parallel(n int, do func(i int)) {
	var next atomic.Int64
	var wg sync.WaitGroup
	for range min(n, runtime.GOMAXPROCS(0)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := next.Add(1) - 1; i < int64(n); i = next.Add(1) - 1 {
				do(int(i))
			}
		}()
	}
	wg.Wait()
}

// load analyses the files on disk, reusing the cache for unchanged ones. It
// returns the paths that are regular files: listed files may have been
// deleted in the worktree, or be symlinks or submodules.
func (s *Scanner) load(paths []string) ([]string, map[string]*fileInfo) {
	entries := make([]*cacheEntry, len(paths))
	parallel(len(paths), func(i int) {
		p := paths[i]
		full := filepath.Join(s.Root, p)
		st, err := os.Lstat(full)
		if err != nil || !st.Mode().IsRegular() {
			return
		}
		if e := s.cache[p]; e != nil && e.mod.Equal(st.ModTime()) && e.size == st.Size() {
			entries[i] = e
			return
		}
		e := &cacheEntry{mod: st.ModTime(), size: st.Size()}
		if lang := languageOf(p); lang != "" {
			src, err := os.ReadFile(full)
			if err != nil {
				e.mod = time.Time{} // try again on the next scan
			}
			e.info = analyzeSrc(p, lang, src)
		}
		entries[i] = e
	})
	var kept []string
	infos := map[string]*fileInfo{}
	cache := make(map[string]*cacheEntry, len(paths)) // forgets deleted files
	for i, p := range paths {
		if e := entries[i]; e != nil {
			kept = append(kept, p)
			cache[p] = e
			fi := e.info // the model links its own copy
			infos[p] = &fi
		}
	}
	s.cache = cache
	return kept, infos
}
