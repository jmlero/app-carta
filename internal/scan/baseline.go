package scan

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"os/exec"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jmlero/app-carta/internal/model"
)

// maxBaselineFiles bounds the history read for very large repositories.
const maxBaselineFiles = 20000

var baselineWindows = []struct {
	Name string
	Days int
}{{"now", 0}, {"1d", 1}, {"7d", 7}, {"30d", 30}, {"90d", 90}}

// structure is the architecture found at one revision.
type structure struct {
	components, externals []string
	relations             []model.Relation
}

// baselines reconstructs the architecture at the start of each activity
// window from git history. Past files are mapped onto today's components by
// path, so both sides use the same vocabulary.
func (s *Scanner) baselines(conts []*container, files map[string]*fileInfo, dirComp map[string]*model.Component) []model.Baseline {
	var groupingKey strings.Builder
	for _, c := range conts {
		for _, comp := range c.Components {
			groupingKey.WriteString(comp.ID + ",")
		}
	}
	var out []model.Baseline
	for _, w := range baselineWindows {
		if w.Days > s.Days {
			continue
		}
		b := model.Baseline{Window: w.Name, Components: []string{}, Externals: []string{}, Relations: []model.Relation{}}
		rev := "HEAD"
		if w.Days > 0 {
			before := time.Now().AddDate(0, 0, -w.Days).Format(time.RFC3339)
			o, _ := exec.Command("git", "-C", s.Root, "rev-list", "-1", "--before="+before, "HEAD").Output()
			rev = strings.TrimSpace(string(o))
		}
		if rev != "" {
			o, err := exec.Command("git", "-C", s.Root, "show", "-s", "--format=%h %ct", rev).Output()
			f := strings.Fields(string(o))
			if err != nil || len(f) != 2 {
				continue // no commits yet
			}
			ts, _ := strconv.ParseInt(f[1], 10, 64)
			b.Rev, b.Time = f[0], time.Unix(ts, 0)
			key := b.Rev + "|" + groupingKey.String()
			st := s.structure[key]
			if st == nil {
				var err error
				if st, err = s.structureAt(b.Rev, conts, files, dirComp); err != nil {
					continue
				}
				s.structure[key] = st
			}
			b.Components, b.Externals, b.Relations = st.components, st.externals, st.relations
		}
		out = append(out, b)
	}
	return out
}

func (s *Scanner) structureAt(rev string, conts []*container, cur map[string]*fileInfo, dirComp map[string]*model.Component) (*structure, error) {
	o, err := exec.Command("git", "-C", s.Root, "ls-tree", "-r", "-z", rev).Output()
	if err != nil {
		return nil, err
	}
	type entry struct{ sha, path string }
	var entries []entry
	missing := map[string]string{} // object id → a path it appears at
	for _, rec := range bytes.Split(o, []byte{0}) {
		meta, p, ok := strings.Cut(string(rec), "\t")
		f := strings.Fields(meta)
		if !ok || len(f) != 3 || f[1] != "blob" || languageOf(p) == "" || ignored(p) {
			continue
		}
		entries = append(entries, entry{f[2], p})
		if s.blobs[f[2]] == nil {
			missing[f[2]] = p
		}
	}
	if len(entries) > maxBaselineFiles {
		return nil, fmt.Errorf("too many files for a baseline")
	}
	if err := s.readBlobs(missing); err != nil {
		return nil, err
	}

	compCont := map[string]*container{}
	shadow := map[*container]*container{}
	var shadows []*container
	for _, c := range conts {
		sc := &container{Container: c.Container, man: c.man}
		shadow[c] = sc
		shadows = append(shadows, sc)
		for _, comp := range c.Components {
			compCont[comp.ID] = c
		}
	}
	past := map[string]*fileInfo{}
	present := map[string]bool{}
	for _, e := range entries {
		base := s.blobs[e.sha]
		if base == nil {
			continue
		}
		var comp *model.Component
		if f := cur[e.path]; f != nil {
			comp = f.comp
		} else {
			comp = nearest(dirComp, path.Dir(e.path))
		}
		if comp == nil {
			continue
		}
		fi := *base
		fi.Path, fi.Lang, fi.Test = e.path, languageOf(e.path), isTest(e.path, languageOf(e.path))
		fi.comp = comp
		fi.cont = shadow[compCont[comp.ID]]
		fi.cont.files = append(fi.cont.files, &fi)
		past[e.path] = &fi
		present[comp.ID] = true
	}

	r := &resolver{files: past, conts: shadows, dirComp: dirComp}
	r.buildIndexes()
	for _, sc := range shadows {
		if len(sc.files) > 0 {
			r.resolveContainer(sc)
		}
	}
	st := &structure{relations: r.relations()}
	for id := range present {
		st.components = append(st.components, id)
	}
	for _, e := range r.externals() {
		st.externals = append(st.externals, e.ID)
	}
	sort.Strings(st.components)
	return st, nil
}

// readBlobs analyses git objects (id → path) in one `git cat-file --batch`
// round trip.
func (s *Scanner) readBlobs(objects map[string]string) error {
	if len(objects) == 0 {
		return nil
	}
	var in strings.Builder
	for sha := range objects {
		in.WriteString(sha + "\n")
	}
	cmd := exec.Command("git", "-C", s.Root, "cat-file", "--batch")
	cmd.Stdin = strings.NewReader(in.String())
	o, err := cmd.Output()
	if err != nil {
		return err
	}
	rd := bufio.NewReader(bytes.NewReader(o))
	for {
		header, err := rd.ReadString('\n')
		if err != nil {
			return nil
		}
		f := strings.Fields(header)
		if len(f) != 3 {
			continue // "<sha> missing"
		}
		size, _ := strconv.Atoi(f[2])
		src := make([]byte, size)
		if _, err := io.ReadFull(rd, src); err != nil {
			return err
		}
		rd.ReadByte() // trailing newline
		p := objects[f[0]]
		fi := analyzeSrc(p, languageOf(p), src)
		s.blobs[f[0]] = &fi
	}
}
