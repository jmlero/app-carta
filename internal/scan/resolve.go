package scan

import (
	"cmp"
	"maps"
	"path"
	"slices"
	"sort"
	"strings"

	"github.com/jmlero/app-carta/internal/model"
)

type relKey struct{ from, to string }

type relWeight struct{ all, tests int }

type resolver struct {
	files   map[string]*fileInfo
	conts   []*container
	dirComp map[string]*model.Component

	pyModules map[string][]*fileInfo // dotted module → files (package __init__ or module)
	npmNames  map[string]*container

	aliases map[*container][]string // tsconfig path patterns, most specific first

	weights map[relKey]relWeight
	systems map[string]*model.External
	libs    map[*container]map[string]int  // third-party library → importing product (non-test) files
	used    map[*container]map[string]bool // external systems product code talks to
}

// resolve links every file's imports to components and external systems.
func (r *resolver) resolve() {
	r.buildIndexes()
	for _, c := range r.conts {
		if len(c.files) > 0 {
			r.resolveContainer(c)
		}
	}
	r.settleGeneric()
}

func (r *resolver) buildIndexes() {
	r.pyModules = map[string][]*fileInfo{}
	r.npmNames = map[string]*container{}
	r.weights = map[relKey]relWeight{}
	r.systems = map[string]*model.External{}
	r.libs = map[*container]map[string]int{}
	r.used = map[*container]map[string]bool{}
	r.aliases = map[*container][]string{}
	for _, c := range r.conts {
		if c.Kind == "node-package" && c.man.Name != "" {
			r.npmNames[c.man.Name] = c
		}
		r.aliases[c] = slices.SortedFunc(maps.Keys(c.man.TSPaths), func(a, b string) int {
			if n := cmp.Compare(strings.Count(a, "*"), strings.Count(b, "*")); n != 0 {
				return n // exact names before wildcards
			}
			return cmp.Or(cmp.Compare(len(b), len(a)), cmp.Compare(a, b))
		})
		for _, f := range c.files {
			if f.Lang != langPy {
				continue
			}
			for _, srcRoot := range []string{c.Path, path.Join(c.Path, "src")} {
				rel := f.Path
				if srcRoot != "" {
					if !strings.HasPrefix(f.Path, srcRoot+"/") {
						continue
					}
					rel = strings.TrimPrefix(f.Path, srcRoot+"/")
				}
				mod := strings.TrimSuffix(rel, ".py")
				mod = strings.TrimSuffix(mod, "/__init__")
				mod = strings.ReplaceAll(mod, "/", ".")
				r.pyModules[mod] = append(r.pyModules[mod], f)
			}
		}
	}
}

func (r *resolver) resolveContainer(c *container) {
	r.libs[c] = map[string]int{}
	r.used[c] = map[string]bool{}
	for _, f := range c.files {
		switch f.Lang {
		case langGo:
			for _, imp := range f.Imports {
				r.resolveGo(c, f, imp)
			}
		case langTS, langJS, langSvelte, langVue:
			for _, imp := range f.Imports {
				r.resolveTS(c, f, imp)
			}
		case langPy:
			for _, imp := range f.PyImports {
				r.resolvePy(c, f, imp)
			}
		}
	}
}

// settleGeneric attributes generic clients (database/sql, an ORM) to the
// engine a container uses, when its product code talks to exactly one.
func (r *resolver) settleGeneric() {
	comps := map[string]*container{}
	for _, c := range r.conts {
		for _, comp := range c.Components {
			comps[comp.ID] = c
		}
	}
	for i := range knownSystems {
		ks := &knownSystems[i]
		generic := r.systems[ks.ID]
		if len(ks.Engines) == 0 || generic == nil {
			continue
		}
		stillUsed := false
		for _, k := range slices.Collect(maps.Keys(r.weights)) {
			if k.to != generic.ID {
				continue
			}
			var engines []string
			for _, id := range ks.Engines {
				if r.used[comps[k.from]][id] {
					engines = append(engines, id)
				}
			}
			if len(engines) != 1 {
				stillUsed = true
				continue
			}
			r.addWeight(relKey{k.from, "ext:" + engines[0]}, r.weights[k])
			delete(r.weights, k)
		}
		if !stillUsed {
			delete(r.systems, ks.ID)
		}
	}
}

func (r *resolver) link(f *fileInfo, to string) {
	if to != "" && to != f.comp.ID {
		w := relWeight{all: 1}
		if f.Test {
			w.tests = 1
		}
		r.addWeight(relKey{f.comp.ID, to}, w)
	}
}

func (r *resolver) addWeight(k relKey, w relWeight) {
	sum := r.weights[k]
	r.weights[k] = relWeight{sum.all + w.all, sum.tests + w.tests}
}

// external records an import that leaves the repository: it may reveal an
// external system (database, API) and is a third-party library otherwise.
func (r *resolver) external(c *container, f *fileInfo, imp, lib string, stdlib bool) {
	if ks := matchSystem(imp); ks != nil {
		ext := r.systems[ks.ID]
		if ext == nil {
			ext = &model.External{ID: "ext:" + ks.ID, Name: ks.Name, Kind: ks.Kind}
			r.systems[ks.ID] = ext
		}
		if !contains(ext.Libraries, lib) {
			ext.Libraries = append(ext.Libraries, lib)
		}
		r.link(f, ext.ID)
		if !f.Test {
			r.used[c][ks.ID] = true
		}
	}
	if !stdlib && lib != "" && !f.Test && f.comp.Role == "" {
		r.libs[c][lib]++
	}
}

func (r *resolver) resolveGo(c *container, f *fileInfo, imp string) {
	var best *container
	for _, o := range r.conts {
		mod := o.man.GoModule
		if mod != "" && (imp == mod || strings.HasPrefix(imp, mod+"/")) && (best == nil || len(mod) > len(best.man.GoModule)) {
			best = o
		}
	}
	if best != nil {
		dir := path.Join(best.Path, strings.TrimPrefix(strings.TrimPrefix(imp, best.man.GoModule), "/"))
		if dir == "" {
			dir = "."
		}
		if comp := r.dirComp[dir]; comp != nil {
			r.link(f, comp.ID)
		}
		return
	}
	first := strings.SplitN(imp, "/", 2)[0]
	stdlib := !strings.Contains(first, ".")
	lib := imp
	if !stdlib {
		lib = goModuleOf(imp, c.Dependencies)
	}
	r.external(c, f, imp, lib, stdlib)
}

// goModuleOf maps an import path to its declared module when possible.
func goModuleOf(imp string, deps []string) string {
	best := ""
	for _, d := range deps {
		if (imp == d || strings.HasPrefix(imp, d+"/")) && len(d) > len(best) {
			best = d
		}
	}
	if best != "" {
		return best
	}
	parts := strings.Split(imp, "/")
	if len(parts) > 3 {
		parts = parts[:3]
	}
	return strings.Join(parts, "/")
}

var tsExts = []string{".ts", ".tsx", ".mts", ".cts", ".js", ".jsx", ".mjs", ".cjs"}

var nodeBuiltins = setOf("assert", "async_hooks", "buffer", "child_process", "cluster", "crypto", "dgram", "dns", "events",
	"fs", "http", "http2", "https", "module", "net", "os", "path", "perf_hooks", "process", "querystring", "readline",
	"stream", "string_decoder", "timers", "tls", "tty", "url", "util", "v8", "vm", "worker_threads", "zlib")

func (r *resolver) resolveTS(c *container, f *fileInfo, spec string) {
	if strings.HasPrefix(spec, ".") {
		if t := r.tsFile(path.Join(path.Dir(f.Path), spec)); t != nil {
			r.link(f, t.comp.ID)
		}
		return
	}
	for _, pattern := range r.aliases[c] {
		prefix, wildcard := strings.CutSuffix(pattern, "*")
		if (wildcard && strings.HasPrefix(spec, prefix)) || spec == pattern {
			rest := strings.TrimPrefix(spec, prefix)
			for _, target := range c.man.TSPaths[pattern] {
				if t := r.tsFile(strings.Replace(target, "*", rest, 1)); t != nil {
					r.link(f, t.comp.ID)
					return
				}
			}
		}
	}
	pkg := npmPackage(spec)
	if o := r.npmNames[pkg]; o != nil {
		sub := strings.TrimPrefix(strings.TrimPrefix(spec, pkg), "/")
		if sub == "" {
			sub = "index" // the package entry point
		}
		for _, base := range []string{path.Join(o.Path, "src", sub), path.Join(o.Path, sub)} {
			if t := r.tsFile(base); t != nil {
				r.link(f, t.comp.ID)
				return
			}
		}
		if o != c {
			r.link(f, o.ID) // the package as a whole
		}
		return
	}
	builtin := strings.HasPrefix(spec, "node:") || strings.HasPrefix(spec, "bun:") || nodeBuiltins[pkg]
	r.external(c, f, spec, pkg, builtin)
}

func npmPackage(spec string) string {
	parts := strings.Split(spec, "/")
	if strings.HasPrefix(spec, "@") && len(parts) > 1 {
		return parts[0] + "/" + parts[1]
	}
	return parts[0]
}

func (r *resolver) tsFile(p string) *fileInfo {
	p = path.Clean(p)
	candidates := []string{p}
	stem := p
	for _, js := range []string{".js", ".jsx", ".mjs", ".cjs"} {
		if s, ok := strings.CutSuffix(p, js); ok {
			stem = s // ESM-style "./x.js" pointing at x.ts
		}
	}
	for _, ext := range tsExts {
		candidates = append(candidates, stem+ext, p+"/index"+ext)
	}
	for _, cand := range candidates {
		if fi := r.files[cand]; fi != nil {
			return fi
		}
	}
	return nil
}

func (r *resolver) resolvePy(c *container, f *fileInfo, imp pyImport) {
	if imp.Level > 0 {
		base := path.Dir(f.Path)
		for i := 1; i < imp.Level; i++ {
			base = path.Dir(base)
		}
		mod := base
		if imp.Module != "" {
			mod = path.Join(base, strings.ReplaceAll(imp.Module, ".", "/"))
		}
		var cands []string
		for _, n := range imp.Names {
			cands = append(cands, path.Join(mod, n))
		}
		cands = append(cands, mod)
		for _, cand := range cands {
			for _, file := range []string{cand + ".py", cand + "/__init__.py"} {
				if t := r.files[file]; t != nil {
					r.link(f, t.comp.ID)
					return
				}
			}
		}
		return
	}
	var cands []string
	for _, n := range imp.Names {
		cands = append(cands, imp.Module+"."+n)
	}
	for m := imp.Module; m != ""; {
		cands = append(cands, m)
		i := strings.LastIndex(m, ".")
		if i < 0 {
			break
		}
		m = m[:i]
	}
	for _, cand := range cands {
		if targets := r.pyModules[cand]; len(targets) > 0 {
			t := targets[0]
			for _, o := range targets {
				if o.cont == c {
					t = o
				}
			}
			r.link(f, t.comp.ID)
			return
		}
	}
	top := strings.SplitN(imp.Module, ".", 2)[0]
	r.external(c, f, imp.Module, top, pyStdlib[top])
}

func (r *resolver) relations() []model.Relation {
	out := []model.Relation{}
	for k, w := range r.weights {
		out = append(out, model.Relation{From: k.from, To: k.to, Weight: w.all, Tests: w.tests})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].From != out[j].From {
			return out[i].From < out[j].From
		}
		return out[i].To < out[j].To
	})
	return out
}

func (r *resolver) externals() []*model.External {
	out := []*model.External{}
	for _, e := range r.systems {
		sort.Strings(e.Libraries)
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
