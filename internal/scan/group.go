package scan

import (
	"maps"
	"path"
	"slices"
	"sort"
	"strings"
)

const (
	minComponents = 6
	maxComponents = 24
	dominantShare = 0.35 // keep splitting a group that holds more than this share of LOC
)

type dirNode struct {
	path     string // relative to the container root
	files    []*fileInfo
	children map[string]*dirNode
	loc      int
}

// group is a candidate component: either a whole directory subtree, or only
// the files placed directly in a directory (flat) plus any small
// subdirectories folded into it (rest).
type group struct {
	node *dirNode
	flat bool
	rest []*dirNode
}

func (g group) loc() int {
	if !g.flat {
		return g.node.loc
	}
	n := 0
	for _, f := range g.node.files {
		n += f.LOC
	}
	for _, d := range g.rest {
		n += d.loc
	}
	return n
}

// splittable reports whether a group may be broken into subgroups. Test and
// documentation trees stay whole: their inner structure is not architecture.
func (g group) splittable() bool {
	return !g.flat && len(g.node.children) > 0 && dirRole(path.Base(g.node.path)) == ""
}

// dirRole classifies directories holding supporting code.
func dirRole(name string) string {
	switch name {
	case "test", "tests", "__tests__", "spec", "specs", "e2e", "testdata", "testing", "fixtures", "benchmarks", "bench":
		return "test"
	case "docs", "doc", "docs_src", "examples", "example", "samples", "demo", "demos":
		return "docs"
	}
	return ""
}

// groupFiles partitions the files of one container into components. It
// starts from top-level directories and keeps splitting the dominant group
// until the container reads as a handful of comparable parts. rel returns a
// file's path relative to the container root.
func groupFiles(files []*fileInfo, rel func(*fileInfo) string) (groups [][]*fileInfo, names []string, dirs []string) {
	root := &dirNode{children: map[string]*dirNode{}}
	for _, f := range files {
		n := root
		n.loc += f.LOC
		dir := path.Dir(rel(f))
		if dir != "." {
			for _, seg := range strings.Split(dir, "/") {
				c := n.children[seg]
				if c == nil {
					c = &dirNode{path: path.Join(n.path, seg), children: map[string]*dirNode{}}
					n.children[seg] = c
				}
				c.loc += f.LOC
				n = c
			}
		}
		n.files = append(n.files, f)
	}

	start := collapse(root)
	cur := expand(start)
	total := root.loc
	for len(cur) < maxComponents {
		best := -1
		for i, g := range cur {
			if g.splittable() && (best < 0 || g.loc() > cur[best].loc()) {
				best = i
			}
		}
		if best < 0 {
			break
		}
		dominant := float64(cur[best].loc()) > dominantShare*float64(total)
		if len(cur) >= minComponents && !dominant {
			break
		}
		node := collapse(cur[best].node)
		repl := expand(node)
		if room := maxComponents - (len(cur) - 1); len(repl) > room {
			if !dominant || room < minComponents {
				break
			}
			repl = fold(node, repl, room)
		}
		cur = append(cur[:best], append(repl, cur[best+1:]...)...)
	}

	sort.Slice(cur, func(i, j int) bool {
		return cur[i].node.path < cur[j].node.path || (cur[i].node.path == cur[j].node.path && cur[i].flat)
	})
	for _, g := range cur {
		var fs []*fileInfo
		collect(g, &fs)
		if len(fs) == 0 {
			continue
		}
		groups = append(groups, fs)
		dirs = append(dirs, g.node.path)
		names = append(names, displayName(start.path, g.node.path))
	}
	return groups, names, dirs
}

// collapse descends through directories that only wrap a single directory
// (src/, src/mypackage/, ...), which carry no architectural meaning.
func collapse(n *dirNode) *dirNode {
	for len(n.files) == 0 && len(n.children) == 1 {
		for _, c := range n.children {
			n = c
		}
	}
	return n
}

func expand(n *dirNode) []group {
	var out []group
	if len(n.files) > 0 {
		out = append(out, group{node: n, flat: true})
	}
	for _, name := range slices.Sorted(maps.Keys(n.children)) {
		out = append(out, group{node: collapse(n.children[name])})
	}
	return out
}

// fold keeps the largest subdirectories of n as groups of their own and
// gathers the rest, with n's own files, into one, so that size groups remain.
func fold(n *dirNode, groups []group, size int) []group {
	rest := group{node: n, flat: true}
	var dirs []group
	for _, g := range groups {
		if !g.flat {
			dirs = append(dirs, g)
		}
	}
	sort.SliceStable(dirs, func(i, j int) bool { return dirs[i].loc() > dirs[j].loc() })
	for _, g := range dirs[size-1:] {
		rest.rest = append(rest.rest, g.node)
	}
	return append(dirs[:size-1:size-1], rest)
}

func collect(g group, out *[]*fileInfo) {
	*out = append(*out, g.node.files...)
	for _, d := range g.rest {
		collect(group{node: d}, out)
	}
	if g.flat {
		return
	}
	for _, c := range g.node.children {
		collect(group{node: c}, out)
	}
}

func displayName(start, p string) string {
	if p == start {
		if p == "" {
			return "(root)"
		}
		return path.Base(p)
	}
	if start != "" {
		return strings.TrimPrefix(p, start+"/")
	}
	return p
}
