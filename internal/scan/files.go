package scan

import (
	"bytes"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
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
// (source files and manifests). Inside git it honours .gitignore.
func listFiles(root string, git bool) ([]string, error) {
	var all []string
	if git {
		out, err := exec.Command("git", "-C", root, "ls-files", "-z", "--cached", "--others", "--exclude-standard").Output()
		if err != nil {
			return nil, err
		}
		for _, p := range bytes.Split(out, []byte{0}) {
			if len(p) > 0 {
				all = append(all, string(p))
			}
		}
	} else {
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
			return nil, err
		}
	}
	var out []string
	seen := map[string]bool{}
	for _, p := range all {
		if seen[p] || ignored(p) {
			continue
		}
		seen[p] = true
		if languageOf(p) == "" && manifestFiles[path.Base(p)] == "" && path.Base(p) != "tsconfig.json" {
			continue
		}
		if st, err := os.Stat(filepath.Join(root, p)); err != nil || !st.Mode().IsRegular() {
			continue // deleted in the worktree, or a symlink/submodule
		}
		out = append(out, p)
	}
	return out, nil
}
