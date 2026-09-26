package scan

import (
	"bytes"
	"go/parser"
	"go/token"
	"path"
	"regexp"
	"strconv"
	"strings"
)

const (
	langTS = "typescript"
	langJS = "javascript"
	langGo = "go"
	langPy = "python"
)

// languageOf returns the supported language of a file, or "" when the file
// is not source code app-carta understands.
func languageOf(p string) string {
	base := path.Base(p)
	switch {
	case strings.HasSuffix(base, ".d.ts"), strings.HasSuffix(base, ".min.js"):
		return ""
	}
	switch path.Ext(base) {
	case ".ts", ".tsx", ".mts", ".cts":
		return langTS
	case ".js", ".jsx", ".mjs", ".cjs":
		return langJS
	case ".go":
		return langGo
	case ".py":
		return langPy
	}
	return ""
}

func isTest(p, lang string) bool {
	base := path.Base(p)
	for _, seg := range strings.Split(path.Dir(p), "/") {
		switch seg {
		case "test", "tests", "__tests__", "spec", "e2e", "testdata":
			return true
		}
	}
	switch lang {
	case langGo:
		return strings.HasSuffix(base, "_test.go")
	case langPy:
		return strings.HasPrefix(base, "test_") || strings.HasSuffix(base, "_test.py") || base == "conftest.py"
	case langTS, langJS:
		return strings.Contains(base, ".test.") || strings.Contains(base, ".spec.")
	}
	return false
}

// countLOC counts non-blank lines that are not pure comments.
func countLOC(src []byte, lang string) int {
	n := 0
	inBlock := false
	for _, raw := range bytes.Split(src, []byte("\n")) {
		line := bytes.TrimSpace(raw)
		if len(line) == 0 {
			continue
		}
		if lang == langPy {
			if line[0] != '#' {
				n++
			}
			continue
		}
		if inBlock {
			if i := bytes.Index(line, []byte("*/")); i >= 0 {
				inBlock = false
				if len(bytes.TrimSpace(line[i+2:])) > 0 {
					n++
				}
			}
			continue
		}
		if bytes.HasPrefix(line, []byte("//")) {
			continue
		}
		if bytes.HasPrefix(line, []byte("/*")) {
			if !bytes.Contains(line[2:], []byte("*/")) {
				inBlock = true
			}
			continue
		}
		n++
	}
	return n
}

// goImports returns the package name and import paths of a Go file.
func goImports(src []byte) (pkg string, imports []string) {
	f, err := parser.ParseFile(token.NewFileSet(), "", src, parser.ImportsOnly)
	if err != nil || f == nil {
		return "", nil
	}
	for _, imp := range f.Imports {
		if p, err := strconv.Unquote(imp.Path.Value); err == nil {
			imports = append(imports, p)
		}
	}
	return f.Name.Name, imports
}

var (
	tsFromRe    = regexp.MustCompile(`(?m)^\s*(?:import|export)\s[^'"]*?\bfrom\s*['"]([^'"\n]+)['"]`)
	tsSideRe    = regexp.MustCompile(`(?m)^\s*import\s*['"]([^'"\n]+)['"]`)
	tsDynamicRe = regexp.MustCompile(`\b(?:require|import)\(\s*['"]([^'"\n]+)['"]\s*\)`)
)

func tsImports(src []byte) []string {
	var out []string
	for _, re := range []*regexp.Regexp{tsFromRe, tsSideRe, tsDynamicRe} {
		for _, m := range re.FindAllSubmatch(src, -1) {
			out = append(out, string(m[1]))
		}
	}
	return out
}

// pyImport is one imported module. Level counts leading dots of a relative
// import; Names are the imported names of a "from x import a, b" statement,
// which may be submodules.
type pyImport struct {
	Module string
	Level  int
	Names  []string
}

var (
	pyImportRe = regexp.MustCompile(`(?m)^\s*import\s+([\w.]+(?:\s+as\s+\w+)?(?:\s*,\s*[\w.]+(?:\s+as\s+\w+)?)*)`)
	pyFromRe   = regexp.MustCompile(`(?m)^\s*from\s+(\.*)([\w.]*)\s+import\s+(\([^)]*\)|[^\n]*)`)
)

func pyImports(src []byte) []pyImport {
	var out []pyImport
	for _, m := range pyImportRe.FindAllSubmatch(src, -1) {
		for _, part := range strings.Split(string(m[1]), ",") {
			if f := strings.Fields(part); len(f) > 0 {
				out = append(out, pyImport{Module: f[0]})
			}
		}
	}
	for _, m := range pyFromRe.FindAllSubmatch(src, -1) {
		imp := pyImport{Level: len(m[1]), Module: string(m[2])}
		names := strings.Trim(string(m[3]), "()")
		for _, part := range strings.FieldsFunc(names, func(r rune) bool { return r == ',' || r == '\n' }) {
			part, _, _ = strings.Cut(part, "#")
			if f := strings.Fields(part); len(f) > 0 && f[0] != "*" && f[0] != "\\" {
				imp.Names = append(imp.Names, f[0])
			}
		}
		out = append(out, imp)
	}
	return out
}
