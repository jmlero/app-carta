package export

import (
	"fmt"
	"io"
	"sort"
	"strings"
	"time"

	"github.com/jmlero/app-carta/internal/model"
)

// Summary writes a plain-text overview: structure, size and what changed
// since `since`.
func Summary(w io.Writer, m *model.Model, since time.Time, label string) {
	a := Aggregate(m, since)
	comps := 0
	for _, c := range m.Containers {
		comps += len(c.Components)
	}
	head := ""
	if m.Git != nil && m.Git.Head != "" {
		head = "  " + m.Git.Branch + "@" + m.Git.Head
	}
	fmt.Fprintf(w, "%s%s\n", m.System.Name, head)
	fmt.Fprintf(w, "%d containers · %d components · %s files · %s LOC (%s) · tests %s\n\n",
		len(m.Containers), comps, num(m.Totals.Files), num(m.Totals.LOC), languages(m.Totals), pct(m.Totals.TestLOC, m.Totals.LOC))

	if m.Git != nil {
		fmt.Fprintf(w, "%-12s %d commits · %s %s lines · %d new files", label, a.Total.Commits, plus(a.Total.Added), minus(a.Total.Deleted), a.Total.NewFiles)
		if a.Total.AgentAdded > 0 {
			fmt.Fprintf(w, " · %s by agents (%s)", pct(a.Total.AgentAdded, a.Total.Added), strings.Join(a.TopAgents(), ", "))
		}
		fmt.Fprintln(w)
		if d := Diff(m, NearestWindow(time.Since(since).Hours()/24)); d != nil {
			fmt.Fprintf(w, "%-12s %d new components · %d new dependencies · %d removed (since %s)\n", "architecture", len(d.Components), len(d.Added), len(d.Removed), d.Baseline.Rev)
			names := componentNames(m)
			for _, id := range d.Components {
				fmt.Fprintf(w, "%-12s + %s\n", "", names[id])
			}
			for _, id := range d.Externals {
				fmt.Fprintf(w, "%-12s + %s (external system)\n", "", names[id])
			}
			for _, r := range d.Added {
				fmt.Fprintf(w, "%-12s + %s → %s\n", "", names[r.From], names[r.To])
			}
			for _, r := range d.Removed {
				fmt.Fprintf(w, "%-12s − %s → %s\n", "", names[r.From], names[r.To])
			}
		}
		if len(m.Git.Commits) > 0 && m.Git.Commits[0].Worktree {
			wt := Aggregate(&model.Model{Git: &model.Git{Commits: m.Git.Commits[:1]}}, time.Now())
			fmt.Fprintf(w, "%-12s %s %s lines in %d files\n", "uncommitted", plus(wt.Total.Added), minus(wt.Total.Deleted), len(m.Git.Commits[0].Changes))
		}
		fmt.Fprintln(w)
	}

	fresh := map[string]bool{}
	if d := Diff(m, NearestWindow(time.Since(since).Hours()/24)); d != nil {
		for _, id := range d.Components {
			fresh[id] = true
		}
	}
	fmt.Fprintf(w, "%-44s %6s %8s %9s %9s\n", "", "FILES", "LOC", "+"+strings.TrimPrefix(label, "last "), "−"+strings.TrimPrefix(label, "last "))
	for _, c := range m.Containers {
		d := a.ContainerDelta(c)
		title := fmt.Sprintf("■ %s  %s", c.Name, c.Technology)
		fmt.Fprintf(w, "%-44s %6s %8s %9s %9s\n", trunc(title, 44), num(c.Stats.Files), num(c.Stats.LOC), plusOrDot(d.Added), minusOrDot(d.Deleted))
		for i, comp := range c.Components {
			branch := "├"
			if i == len(c.Components)-1 {
				branch = "└"
			}
			cd := a.Components[comp.ID]
			if cd == nil {
				cd = &Delta{}
			}
			mark := ""
			if fresh[comp.ID] || (len(fresh) == 0 && cd.NewFiles > 0 && cd.NewFiles == comp.Stats.Files) {
				mark = "  new"
			}
			fmt.Fprintf(w, "  %s %-40s %6s %8s %9s %9s%s\n", branch, trunc(comp.Name, 40), num(comp.Stats.Files), num(comp.Stats.LOC), plusOrDot(cd.Added), minusOrDot(cd.Deleted), mark)
		}
	}
	if len(m.Externals) > 0 {
		fmt.Fprintln(w)
		users := map[string]map[string]bool{}
		owner := map[string]string{}
		for _, c := range m.Containers {
			for _, comp := range c.Components {
				owner[comp.ID] = c.Name
			}
		}
		for _, r := range m.Relations {
			if strings.HasPrefix(r.To, "ext:") {
				if users[r.To] == nil {
					users[r.To] = map[string]bool{}
				}
				users[r.To][owner[r.From]] = true
			}
		}
		for _, e := range m.Externals {
			var us []string
			for u := range users[e.ID] {
				us = append(us, u)
			}
			sort.Strings(us)
			fmt.Fprintf(w, "◇ %s (%s) ← %s\n", e.Name, e.Kind, strings.Join(us, ", "))
		}
	}
}

// componentNames labels every element id as "container/component".
func componentNames(m *model.Model) map[string]string {
	names := map[string]string{}
	for _, c := range m.Containers {
		names[c.ID] = c.Name
		for _, comp := range c.Components {
			names[comp.ID] = c.Name + "/" + comp.Name
			if comp.Name == c.Name {
				names[comp.ID] = c.Name
			}
		}
	}
	for _, e := range m.Externals {
		names[e.ID] = e.Name
	}
	return names
}

func languages(s model.Stats) string {
	type kv struct {
		k string
		v int
	}
	var list []kv
	for k, v := range s.Languages {
		list = append(list, kv{k, v})
	}
	sort.Slice(list, func(i, j int) bool { return list[i].v > list[j].v })
	var parts []string
	for _, e := range list {
		if e.v*100 >= s.LOC {
			parts = append(parts, fmt.Sprintf("%s %s", e.k, pct(e.v, s.LOC)))
		}
	}
	return strings.Join(parts, " · ")
}

func num(n int) string {
	s := fmt.Sprint(n)
	var b strings.Builder
	for i, r := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(r)
	}
	return b.String()
}

func pct(a, b int) string {
	if b == 0 {
		return "0%"
	}
	return fmt.Sprintf("%d%%", (a*100+b/2)/b)
}

func plus(n int) string  { return "+" + num(n) }
func minus(n int) string { return "−" + num(n) }

func plusOrDot(n int) string {
	if n == 0 {
		return "·"
	}
	return plus(n)
}

func minusOrDot(n int) string {
	if n == 0 {
		return "·"
	}
	return minus(n)
}

func trunc(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}
