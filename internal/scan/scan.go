// Package scan turns a repository on disk into a C4 model: manifests become
// containers, directories become components, imports become relations.
package scan

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/jmlero/app-carta/internal/gitstat"
	"github.com/jmlero/app-carta/internal/model"
)

type fileInfo struct {
	Path      string
	Lang      string
	LOC       int
	Lines     int
	Test      bool
	GoPkg     string
	Imports   []string
	PyImports []pyImport

	cont *container
	comp *model.Component
}

type container struct {
	*model.Container
	man   *manifest
	files []*fileInfo
}

type cacheEntry struct {
	mod  time.Time
	size int64
	info fileInfo
}

// Scanner scans one repository. It caches per-file analysis and git
// history, so rescanning an unchanged repository is cheap.
type Scanner struct {
	Root string // absolute path
	Days int    // git history window

	mu        sync.Mutex
	cache     map[string]*cacheEntry
	blobs     map[string]*fileInfo // analysed git blobs by object id
	structure map[string]*structure
	revs      []baseRev // window starts found at revsAt, for revsHead
	revsHead  string
	revsAt    time.Time
	git       gitstat.Collector
}

func New(root string, days int) (*Scanner, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	if st, err := os.Stat(abs); err != nil || !st.IsDir() {
		return nil, fmt.Errorf("%s is not a directory", root)
	}
	return &Scanner{Root: abs, Days: days, blobs: map[string]*fileInfo{}, structure: map[string]*structure{}}, nil
}

func (s *Scanner) Scan() (*model.Model, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	paths, inGit, err := listFiles(s.Root)
	if err != nil {
		return nil, err
	}

	// Run Git concurrently. Only the worktree metadata needs the file cache.
	var git *model.Git
	var wg sync.WaitGroup
	loaded := make(chan struct{})
	if inGit {
		wg.Add(1)
		go func() {
			defer wg.Done()
			keep := func(p string) bool { return languageOf(p) != "" && !ignored(p) }
			source := func(p string) (int, time.Time, bool) {
				<-loaded
				if e := s.cache[p]; e != nil {
					return e.info.Lines, e.mod, true
				}
				return 0, time.Time{}, false
			}
			git, _ = s.git.Collect(s.Root, s.Days, keep, DetectAgent, source)
		}()
	}
	paths, infos := s.load(paths)
	close(loaded)
	read := func(p string) []byte {
		src, _ := os.ReadFile(filepath.Join(s.Root, p))
		return src
	}
	m, conts, files, dirComp := s.buildModel(paths, read, func(p, _ string) *fileInfo { return infos[p] })
	wg.Wait()
	if git != nil {
		// Commits are cached between scans; the model gets its own changes,
		// mapped onto the current components.
		for ci := range git.Commits {
			changes := slices.Clone(git.Commits[ci].Changes)
			for i := range changes {
				ch := &changes[i]
				if f := files[ch.Path]; f != nil {
					ch.Component = f.comp.ID
				} else if comp := nearest(dirComp, path.Dir(ch.Path)); comp != nil {
					ch.Component = comp.ID
				}
			}
			git.Commits[ci].Changes = changes
		}
		m.Git = git
		// Window starts move with the clock, but far slower than rescans.
		if s.revsHead != git.Head || time.Since(s.revsAt) > revsMaxAge {
			s.revs, s.revsHead, s.revsAt = s.baselineRevs(), git.Head, time.Now()
		}
		m.Baselines = s.baselines(s.revs, conts, files, dirComp)
	}
	return m, nil
}

// buildModel uses the same detection rules for the worktree and Git snapshots.
func (s *Scanner) buildModel(paths []string, read func(string) []byte, analyze func(string, string) *fileInfo) (*model.Model, []*container, map[string]*fileInfo, map[string]*model.Component) {
	name := filepath.Base(s.Root)
	m := &model.Model{
		Version:     model.Version,
		GeneratedAt: time.Now(),
		Root:        s.Root,
		System:      model.System{ID: slug(name), Name: name},
		Containers:  []*model.Container{},
		Externals:   []*model.External{},
		Relations:   []model.Relation{},
	}

	conts := s.containers(paths, read)
	files := map[string]*fileInfo{}
	for _, p := range paths {
		if lang := languageOf(p); lang != "" {
			fi := analyze(p, lang)
			fi.cont = owner(conts, p)
			fi.cont.files = append(fi.cont.files, fi)
			files[p] = fi
		}
	}

	dirComp := map[string]*model.Component{} // directory → component owning its files
	usedIDs := map[string]bool{}
	for _, c := range conts {
		if len(c.files) == 0 {
			continue
		}
		c.ID = uniqueID(slug(c.Name), usedIDs)
		m.Containers = append(m.Containers, c.Container)
		sort.Slice(c.files, func(i, j int) bool { return c.files[i].Path < c.files[j].Path })
		groups, names, dirs := groupFiles(c.files, func(f *fileInfo) string { return relTo(c.Path, f.Path) })
		for i, g := range groups {
			sort.Slice(g, func(a, b int) bool { return g[a].Path < g[b].Path })
			key := dirs[i]
			if key == "" {
				key = "."
			}
			comp := &model.Component{ID: c.ID + ":" + key, Name: names[i], Path: path.Join(c.Path, dirs[i])}
			if names[i] == "(root)" {
				comp.Name = c.Name
			}
			for _, f := range g {
				f.comp = comp
				comp.Files = append(comp.Files, &model.File{Path: f.Path, Language: f.Lang, LOC: f.LOC, Test: f.Test})
				addStats(&comp.Stats, f)
				dirComp[path.Dir(f.Path)] = comp
			}
			comp.Language = dominant(comp.Stats.Languages)
			comp.Role = componentRole(comp)
			c.Components = append(c.Components, comp)
			mergeStats(&c.Stats, comp.Stats)
		}
		c.Language = dominant(c.Stats.Languages)
		mergeStats(&m.Totals, c.Stats)
	}

	r := &resolver{files: files, conts: conts, dirComp: dirComp}
	r.resolve()
	m.Relations = r.relations()
	m.Externals = r.externals()
	for _, c := range conts {
		if len(c.files) > 0 {
			describe(c, r.libs[c])
		}
	}

	return m, conts, files, dirComp
}

// containers creates one container per directory holding a manifest, plus a
// root container for sources outside any manifest.
func (s *Scanner) containers(paths []string, read func(string) []byte) []*container {
	byDir := map[string]map[string][]byte{}
	for _, p := range paths {
		base := path.Base(p)
		if manifestFiles[base] == "" {
			continue
		}
		dir := relDir(p)
		if byDir[dir] == nil {
			byDir[dir] = map[string][]byte{}
		}
		byDir[dir][base] = read(p)
	}
	var out []*container
	if _, ok := byDir[""]; !ok {
		byDir[""] = nil
	}
	for dir, mans := range byDir {
		c := &container{Container: &model.Container{Path: dir, Kind: "directory", Name: path.Base(dir)}}
		if dir == "" {
			c.Name = filepath.Base(s.Root)
		}
		// Merge every manifest in the directory; the highest-priority one names it.
		for i := len(manifestPriority) - 1; i >= 0; i-- {
			file := manifestPriority[i]
			src, ok := mans[file]
			if !ok {
				continue
			}
			man := parseManifest(dir, file, src, read)
			if c.man != nil {
				man.Deps = append(man.Deps, c.man.Deps...)
				if man.TSPaths == nil {
					man.TSPaths = c.man.TSPaths
				}
				man.Entry = man.Entry || c.man.Entry
			}
			c.man = man
			c.Kind = man.Kind
			if man.Name != "" {
				c.Name = man.Name
			}
		}
		if c.man == nil {
			c.man = &manifest{Dir: dir}
		}
		c.Dependencies = dedupe(c.man.Deps)
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
}

// owner returns the container whose directory is the closest ancestor of p.
func owner(conts []*container, p string) *container {
	var best *container
	for _, c := range conts {
		if (c.Path == "" || strings.HasPrefix(p, c.Path+"/")) && (best == nil || len(c.Path) > len(best.Path)) {
			best = c
		}
	}
	return best
}

func analyzeSrc(p, lang string, src []byte) fileInfo {
	fi := fileInfo{Path: p, Lang: lang, Test: isTest(p, lang)}
	fi.LOC, fi.Lines = countLOC(src, lang)
	switch lang {
	case langGo:
		fi.GoPkg, fi.Imports = goImports(src)
	case langTS, langJS, langSvelte, langVue:
		fi.Imports = tsImports(src)
	case langPy:
		fi.PyImports = pyImports(src)
	}
	return fi
}

// describe sets a container's technology label and shape from the
// frameworks it declares, or else the one most imported by product code.
func describe(c *container, libs map[string]int) {
	tech := languageNames[c.Language]
	c.Shape = "library"
	fw := findFramework(c.Dependencies, nil)
	if fw == nil {
		fw = findFramework(nil, libs)
	}
	if fw != nil {
		c.Shape = fw.Shape
		if fw.Name != tech {
			tech += " · " + fw.Name
		}
	} else {
		for _, f := range c.files {
			base := path.Base(f.Path)
			if (f.GoPkg == "main" && !f.Test) || base == "__main__.py" || base == "manage.py" || base == "main.py" {
				c.Shape = "app"
			}
		}
		if c.man.Entry {
			c.Shape = "cli"
		}
	}
	c.Technology = tech
	if len(c.Dependencies) == 0 && c.Kind == "directory" {
		for l := range libs {
			c.Dependencies = append(c.Dependencies, l)
		}
		sort.Strings(c.Dependencies)
	}
}

// findFramework returns the first framework (in table order) among declared
// deps, or the framework imported by the most files.
func findFramework(deps []string, libs map[string]int) *framework {
	var best *framework
	bestN := 0
	for i := range frameworks {
		fw := &frameworks[i]
		for _, d := range deps {
			if libMatches(d, fw.Lib) {
				return fw
			}
		}
		n := 0
		for l, count := range libs {
			if libMatches(l, fw.Lib) {
				n += count
			}
		}
		if n > bestN {
			best, bestN = fw, n
		}
	}
	return best
}

// componentRole marks components made only of tests or docs/examples.
func componentRole(comp *model.Component) string {
	allTests := true
	for _, f := range comp.Files {
		allTests = allTests && f.Test
	}
	if allTests {
		return "test"
	}
	for _, seg := range strings.Split(comp.Path, "/") {
		if r := dirRole(seg); r != "" {
			return r
		}
	}
	return ""
}

func addStats(s *model.Stats, f *fileInfo) {
	if s.Languages == nil {
		s.Languages = map[string]int{}
	}
	s.Files++
	s.LOC += f.LOC
	if f.Test {
		s.TestLOC += f.LOC
	}
	s.Languages[f.Lang] += f.LOC
}

func mergeStats(dst *model.Stats, src model.Stats) {
	if dst.Languages == nil {
		dst.Languages = map[string]int{}
	}
	dst.Files += src.Files
	dst.LOC += src.LOC
	dst.TestLOC += src.TestLOC
	for k, v := range src.Languages {
		dst.Languages[k] += v
	}
}

func dominant(langs map[string]int) string {
	best, n := "", -1
	for l, v := range langs {
		if v > n || (v == n && l < best) {
			best, n = l, v
		}
	}
	return best
}

func nearest(dirComp map[string]*model.Component, dir string) *model.Component {
	for {
		if c := dirComp[dir]; c != nil {
			return c
		}
		if dir == "." || dir == "" || dir == "/" {
			return nil
		}
		dir = path.Dir(dir)
	}
}

func relDir(p string) string {
	if d := path.Dir(p); d != "." {
		return d
	}
	return ""
}

func relTo(dir, p string) string {
	if dir == "" {
		return p
	}
	return strings.TrimPrefix(p, dir+"/")
}

var slugRe = regexp.MustCompile(`[^a-z0-9]+`)

func slug(s string) string {
	s = strings.Trim(slugRe.ReplaceAllString(strings.ToLower(s), "-"), "-")
	if s == "" {
		return "root"
	}
	return s
}

func uniqueID(id string, used map[string]bool) string {
	out := id
	for i := 2; used[out]; i++ {
		out = fmt.Sprintf("%s-%d", id, i)
	}
	used[out] = true
	return out
}

func dedupe(in []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	sort.Strings(out)
	return out
}
