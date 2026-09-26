package export

import (
	"sort"
	"time"

	"github.com/jmlero/app-carta/internal/model"
)

// Delta is the activity of one element within a time window.
type Delta struct {
	Added, Deleted, NewFiles, Commits int
	AgentAdded                        int
}

// Activity aggregates git changes since a point in time, per component and
// in total. Uncommitted work always counts.
type Activity struct {
	Since      time.Time
	Total      Delta
	Components map[string]*Delta
	Agents     map[string]int // lines added per agent
}

func Aggregate(m *model.Model, since time.Time) *Activity {
	a := &Activity{Since: since, Components: map[string]*Delta{}, Agents: map[string]int{}}
	if m.Git == nil {
		return a
	}
	for _, c := range m.Git.Commits {
		if !c.Worktree && c.Time.Before(since) {
			continue
		}
		if !c.Worktree {
			a.Total.Commits++
		}
		touched := map[string]bool{}
		for _, ch := range c.Changes {
			d := a.Components[ch.Component]
			if d == nil {
				d = &Delta{}
				a.Components[ch.Component] = d
			}
			for _, t := range []*Delta{d, &a.Total} {
				t.Added += ch.Added
				t.Deleted += ch.Deleted
				if ch.New {
					t.NewFiles++
				}
				if c.Agent != "" {
					t.AgentAdded += ch.Added
				}
			}
			if c.Agent != "" {
				a.Agents[c.Agent] += ch.Added
			}
			if !touched[ch.Component] && !c.Worktree {
				d.Commits++
				touched[ch.Component] = true
			}
		}
	}
	return a
}

// ContainerDelta sums the activity of a container's components.
func (a *Activity) ContainerDelta(c *model.Container) Delta {
	var out Delta
	for _, comp := range c.Components {
		if d := a.Components[comp.ID]; d != nil {
			out.Added += d.Added
			out.Deleted += d.Deleted
			out.NewFiles += d.NewFiles
			out.Commits += d.Commits
			out.AgentAdded += d.AgentAdded
		}
	}
	return out
}

// TopAgents returns agent names ordered by lines added.
func (a *Activity) TopAgents() []string {
	var names []string
	for n := range a.Agents {
		names = append(names, n)
	}
	sort.Slice(names, func(i, j int) bool { return a.Agents[names[i]] > a.Agents[names[j]] })
	return names
}

// ArchDiff is the structural change between a baseline and now.
type ArchDiff struct {
	Baseline   *model.Baseline
	Components []string // new component ids
	Externals  []string // new external system ids
	Added      []model.Relation
	Removed    []model.Relation
}

// Diff compares the model with its baseline for a window ("1d", "7d", ...).
// Relations from test and docs components are ignored.
func Diff(m *model.Model, window string) *ArchDiff {
	var b *model.Baseline
	for i := range m.Baselines {
		if m.Baselines[i].Window == window && m.Baselines[i].Rev != "" {
			b = &m.Baselines[i]
		}
	}
	if b == nil {
		return nil
	}
	support := map[string]bool{}
	d := &ArchDiff{Baseline: b}
	had := map[string]bool{}
	for _, id := range b.Components {
		had[id] = true
	}
	for _, c := range m.Containers {
		for _, comp := range c.Components {
			support[comp.ID] = comp.Role != ""
			if !had[comp.ID] {
				d.Components = append(d.Components, comp.ID)
			}
		}
	}
	hadExt := map[string]bool{}
	for _, id := range b.Externals {
		hadExt[id] = true
	}
	for _, e := range m.Externals {
		if !hadExt[e.ID] {
			d.Externals = append(d.Externals, e.ID)
		}
	}
	key := func(r model.Relation) string { return r.From + "→" + r.To }
	index := func(rels []model.Relation) map[string]model.Relation {
		out := map[string]model.Relation{}
		for _, r := range rels {
			if !support[r.From] {
				out[key(r)] = r
			}
		}
		return out
	}
	cur, old := index(m.Relations), index(b.Relations)
	for k, r := range cur {
		if _, ok := old[k]; !ok {
			d.Added = append(d.Added, r)
		}
	}
	for k, r := range old {
		if _, ok := cur[k]; !ok {
			d.Removed = append(d.Removed, r)
		}
	}
	byKey := func(rs []model.Relation) func(i, j int) bool {
		return func(i, j int) bool { return key(rs[i]) < key(rs[j]) }
	}
	sort.Slice(d.Added, byKey(d.Added))
	sort.Slice(d.Removed, byKey(d.Removed))
	sort.Strings(d.Components)
	return d
}

// NearestWindow maps a duration in days to the closest baseline window.
func NearestWindow(days float64) string {
	best, bestDiff := "now", days
	for _, w := range []struct {
		name string
		days float64
	}{{"1d", 1}, {"7d", 7}, {"30d", 30}, {"90d", 90}} {
		if diff := abs(days - w.days); diff < bestDiff {
			best, bestDiff = w.name, diff
		}
	}
	return best
}

func abs(f float64) float64 {
	if f < 0 {
		return -f
	}
	return f
}
