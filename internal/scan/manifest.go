package scan

import (
	"bufio"
	"bytes"
	"encoding/json"
	"path"
	"regexp"
	"sort"
	"strings"
)

// manifest describes a container root detected from a build manifest.
type manifest struct {
	Dir        string // repo-relative directory, "" for the root
	Kind       string // go-module | node-package | python-project
	Name       string
	GoModule   string              // module path for go.mod
	Deps       []string            // declared third-party dependencies
	Entry      bool                // declares an executable entry point (bin / scripts)
	TSPaths    map[string][]string // tsconfig "paths", already joined with baseUrl
	Workspaces bool
}

var manifestFiles = map[string]string{
	"go.mod":           "go-module",
	"package.json":     "node-package",
	"pyproject.toml":   "python-project",
	"setup.py":         "python-project",
	"setup.cfg":        "python-project",
	"requirements.txt": "python-project",
	"Pipfile":          "python-project",
}

// manifestPriority decides which file names a python project when several exist.
var manifestPriority = []string{"go.mod", "package.json", "pyproject.toml", "setup.py", "setup.cfg", "Pipfile", "requirements.txt"}

func parseManifest(dir, file string, src []byte, read func(string) []byte) *manifest {
	m := &manifest{Dir: dir, Kind: manifestFiles[file], Name: path.Base(dir)}
	if dir == "" {
		m.Name = ""
	}
	switch file {
	case "go.mod":
		parseGoMod(m, src)
	case "package.json":
		parsePackageJSON(m, src)
		m.TSPaths = parseTSConfig(dir, read(path.Join(dir, "tsconfig.json")))
		if m.TSPaths == nil {
			// SvelteKit generates this alias outside the versioned tsconfig.
			lib := path.Join(dir, "src/lib")
			m.TSPaths = map[string][]string{"$lib": {lib}, "$lib/*": {lib + "/*"}}
		}
	case "pyproject.toml":
		parsePyproject(m, src)
	case "setup.py":
		if mm := regexp.MustCompile(`name\s*=\s*['"]([^'"]+)['"]`).FindSubmatch(src); mm != nil {
			m.Name = string(mm[1])
		}
	case "requirements.txt":
		m.Deps = parseRequirements(src)
	}
	sort.Strings(m.Deps)
	return m
}

func parseGoMod(m *manifest, src []byte) {
	inRequire := false
	sc := bufio.NewScanner(bytes.NewReader(src))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		switch {
		case strings.HasPrefix(line, "module "):
			m.GoModule = strings.Trim(strings.TrimSpace(strings.TrimPrefix(line, "module ")), `"`)
			m.Name = path.Base(majorVersionRe.ReplaceAllString(m.GoModule, ""))
		case line == "require (":
			inRequire = true
		case inRequire && line == ")":
			inRequire = false
		case strings.HasPrefix(line, "require ") || inRequire:
			line = strings.TrimPrefix(line, "require ")
			if f := strings.Fields(line); len(f) >= 2 && !strings.Contains(line, "// indirect") {
				m.Deps = append(m.Deps, f[0])
			}
		}
	}
}

func parsePackageJSON(m *manifest, src []byte) {
	var pj struct {
		Name            string            `json:"name"`
		Bin             json.RawMessage   `json:"bin"`
		Dependencies    map[string]string `json:"dependencies"`
		DevDependencies map[string]string `json:"devDependencies"`
		Workspaces      json.RawMessage   `json:"workspaces"`
	}
	if json.Unmarshal(src, &pj) != nil {
		return
	}
	if pj.Name != "" {
		m.Name = pj.Name
	}
	m.Entry = len(pj.Bin) > 0
	m.Workspaces = len(pj.Workspaces) > 0
	for d := range pj.Dependencies {
		m.Deps = append(m.Deps, d)
	}
}

// parseTSConfig extracts compilerOptions.paths as repo-relative prefixes.
func parseTSConfig(dir string, src []byte) map[string][]string {
	if src == nil {
		return nil
	}
	var cfg struct {
		CompilerOptions struct {
			BaseURL string              `json:"baseUrl"`
			Paths   map[string][]string `json:"paths"`
		} `json:"compilerOptions"`
	}
	if json.Unmarshal(stripJSONC(src), &cfg) != nil || len(cfg.CompilerOptions.Paths) == 0 {
		return nil
	}
	base := path.Join(dir, cfg.CompilerOptions.BaseURL)
	out := map[string][]string{}
	for k, targets := range cfg.CompilerOptions.Paths {
		for _, t := range targets {
			out[k] = append(out[k], path.Join(base, t))
		}
	}
	return out
}

// stripJSONC removes comments and trailing commas so tsconfig files parse.
func stripJSONC(src []byte) []byte {
	var out bytes.Buffer
	inStr, esc := false, false
	for i := 0; i < len(src); i++ {
		c := src[i]
		if inStr {
			out.WriteByte(c)
			switch {
			case esc:
				esc = false
			case c == '\\':
				esc = true
			case c == '"':
				inStr = false
			}
			continue
		}
		switch {
		case c == '"':
			inStr = true
			out.WriteByte(c)
		case c == '/' && i+1 < len(src) && src[i+1] == '/':
			for i < len(src) && src[i] != '\n' {
				i++
			}
			out.WriteByte('\n')
		case c == '/' && i+1 < len(src) && src[i+1] == '*':
			i += 2
			for i+1 < len(src) && !(src[i] == '*' && src[i+1] == '/') {
				i++
			}
			i++
		default:
			out.WriteByte(c)
		}
	}
	return regexp.MustCompile(`,(\s*[}\]])`).ReplaceAll(out.Bytes(), []byte("$1"))
}

// parsePyproject reads just enough TOML: [project] name/dependencies/scripts
// and [tool.poetry] name/dependencies/scripts.
func parsePyproject(m *manifest, src []byte) {
	section := ""
	inDeps := false
	sc := bufio.NewScanner(bytes.NewReader(src))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || line[0] == '#' {
			continue
		}
		if inDeps {
			if strings.HasPrefix(line, "]") {
				inDeps = false
				continue
			}
			if d := reqName(strings.Trim(line, `"', `)); d != "" {
				m.Deps = append(m.Deps, d)
			}
			continue
		}
		if strings.HasPrefix(line, "[") {
			section = strings.Trim(line, "[] ")
			continue
		}
		key, val, ok := strings.Cut(line, "=")
		key, val = strings.TrimSpace(key), strings.TrimSpace(val)
		switch {
		case section == "project.scripts" || section == "tool.poetry.scripts":
			m.Entry = true
		case (section == "project" || section == "tool.poetry") && key == "name" && ok:
			m.Name = strings.Trim(val, `"'`)
		case section == "project" && key == "dependencies" && ok:
			rest := strings.TrimPrefix(val, "[")
			for _, d := range strings.Split(strings.TrimSuffix(rest, "]"), ",") {
				if n := reqName(strings.Trim(strings.TrimSpace(d), `"'`)); n != "" {
					m.Deps = append(m.Deps, n)
				}
			}
			inDeps = !strings.HasSuffix(val, "]")
		case section == "tool.poetry.dependencies" && ok && key != "python":
			m.Deps = append(m.Deps, strings.ToLower(key))
		}
	}
}

func parseRequirements(src []byte) []string {
	var deps []string
	for _, line := range strings.Split(string(src), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || line[0] == '#' || line[0] == '-' {
			continue
		}
		if d := reqName(line); d != "" {
			deps = append(deps, d)
		}
	}
	return deps
}

var majorVersionRe = regexp.MustCompile(`/v[0-9]+$`)

var reqNameRe = regexp.MustCompile(`^([A-Za-z0-9][A-Za-z0-9._-]*)`)

// reqName extracts the distribution name from a PEP 508 requirement.
func reqName(s string) string {
	if m := reqNameRe.FindString(s); m != "" {
		return strings.ToLower(m)
	}
	return ""
}
