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
	langTS     = "typescript"
	langJS     = "javascript"
	langGo     = "go"
	langPy     = "python"
	langSvelte = "svelte"
	langVue    = "vue"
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
	case ".svelte":
		return langSvelte
	case ".vue":
		return langVue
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
	case langTS, langJS, langSvelte, langVue:
		return strings.Contains(base, ".test.") || strings.Contains(base, ".spec.")
	}
	return false
}

var cBlockEnd, htmlBlockEnd = []byte("*/"), []byte("-->")

// countLOC counts code (excluding blanks and comments) and the physical
// lines Git would report for an untracked file.
func countLOC(src []byte, lang string) (code, lines int) {
	var blockEnd []byte // closing marker of the block comment being skipped
	for raw := range bytes.Lines(src) {
		lines++
		line := bytes.TrimSpace(raw)
		if len(line) == 0 {
			continue
		}
		if lang == langPy {
			if line[0] != '#' {
				code++
			}
			continue
		}
		if blockEnd != nil {
			if _, rest, ok := bytes.Cut(line, blockEnd); ok {
				blockEnd = nil
				if len(bytes.TrimSpace(rest)) > 0 {
					code++
				}
			}
			continue
		}
		if bytes.HasPrefix(line, []byte("//")) {
			continue
		}
		if bytes.HasPrefix(line, []byte("/*")) {
			if !bytes.Contains(line[2:], cBlockEnd) {
				blockEnd = cBlockEnd
			}
			continue
		}
		if (lang == langSvelte || lang == langVue) && bytes.HasPrefix(line, []byte("<!--")) {
			if !bytes.Contains(line[4:], htmlBlockEnd) {
				blockEnd = htmlBlockEnd
			}
			continue
		}
		code++
	}
	return code, lines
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
