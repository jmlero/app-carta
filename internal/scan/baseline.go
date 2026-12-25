package scan

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"maps"
	"os/exec"
	"path"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jmlero/app-carta/internal/model"
)

// Bounds on the history read for very large repositories.
const (
	maxBaselineFiles = 20000
	maxBlobSize      = 16 << 20
)

// revsMaxAge bounds how long the commits at the window starts are reused.
const revsMaxAge = 5 * time.Minute

var baselineWindows = []struct {
	Name string
	Days int
}{{"now", 0}, {"1d", 1}, {"7d", 7}, {"30d", 30}, {"90d", 90}}

// structure is the architecture found at one revision.
type structure struct {
	components, externals []string
	relations             []model.Relation
	blobs                 []string // git objects it was built from
}

// baseRev is the commit HEAD pointed at when an activity window started; its
// rev is empty when the repository is younger than the window.
type baseRev struct {
	window, rev string
	time        time.Time
}

func (s *Scanner) baselineRevs() []baseRev {
	revs := make([]baseRev, len(baselineWindows))
	now := time.Now()
	parallel(len(baselineWindows), func(i int) {
		w := baselineWindows[i]
		if w.Days > s.Days {
			return
		}
		args := []string{"-C", s.Root, "rev-list", "-1", "--format=%h %ct"}
		if w.Days > 0 {
			args = append(args, "--before="+now.AddDate(0, 0, -w.Days).Format(time.RFC3339))
		}
		o, _ := exec.Command("git", append(args, "HEAD")...).Output()
		_, line, _ := strings.Cut(string(o), "\n") // after "commit <hash>"
		b := baseRev{window: w.Name}
		if f := strings.Fields(line); len(f) == 2 {
			ts, _ := strconv.ParseInt(f[1], 10, 64)
			b.rev, b.time = f[0], time.Unix(ts, 0)
		} else if w.Days == 0 {
			return // no commits yet
		}
		revs[i] = b
	})
	return slices.DeleteFunc(revs, func(b baseRev) bool { return b.window == "" })
}

// baselines reconstructs the architecture at the start of each activity
// window from git history. Past files are mapped onto today's components by
// path, so both sides use the same vocabulary.
func (s *Scanner) baselines(revs []baseRev, conts []*container, files map[string]*fileInfo, dirComp map[string]*model.Component) []model.Baseline {
	// Past imports resolve through today's components and manifests.
	h := fnv.New64a()
	for _, c := range conts {
		fmt.Fprintf(h, "%v", *c.man)
		for _, comp := range c.Components {
			fmt.Fprint(h, comp.ID, ",")
		}
	}
	key := func(rev string) string { return fmt.Sprintf("%s|%x", rev, h.Sum64()) }

	var missing []string
	current := map[string]*structure{}
	for _, b := range revs {
		if b.rev == "" || slices.Contains(missing, b.rev) {
			continue
		}
		if st := s.structure[key(b.rev)]; st != nil {
			current[key(b.rev)] = st
		} else {
			missing = append(missing, b.rev)
		}
	}
	if len(missing) > 0 {
		trees := s.readTrees(missing)
		for i, rev := range missing {
			if trees[i] != nil {
				current[key(rev)] = s.structureOf(trees[i], conts, files, dirComp)
			}
		}
		// Keep only what the current windows are built from.
		blobs := map[string]*fileInfo{}
		for _, st := range current {
			for _, sha := range st.blobs {
				blobs[sha] = s.blobs[sha]
			}
		}
		s.blobs = blobs
	}
	s.structure = current

	var out []model.Baseline
	for _, r := range revs {
		b := model.Baseline{Window: r.window, Rev: r.rev, Time: r.time, Components: []string{}, Externals: []string{}, Relations: []model.Relation{}}
		if r.rev != "" {
			st := current[key(r.rev)]
			if st == nil {
				continue
			}
			b.Components, b.Externals, b.Relations = st.components, st.externals, st.relations
		}
		out = append(out, b)
	}
	return out
}

// readTrees lists the source files at each revision and analyses the
// contents not seen before. A revision that cannot be read, or is too large,
// is nil.
func (s *Scanner) readTrees(revs []string) [][]treeFile {
	trees := make([][]treeFile, len(revs))
	parallel(len(revs), func(i int) {
		o, err := exec.Command("git", "-C", s.Root, "ls-tree", "-r", "-z", revs[i]).Output()
		if err != nil {
			return
		}
		entries := []treeFile{}
		for rec := range strings.SplitSeq(string(o), "\x00") {
			meta, p, ok := strings.Cut(rec, "\t")
			f := strings.Fields(meta)
			if ok && len(f) == 3 && regularBlob(f) && languageOf(p) != "" && !ignored(p) {
				entries = append(entries, treeFile{hash: f[2], path: p})
			}
		}
		if len(entries) <= maxBaselineFiles {
			trees[i] = entries
		}
	})
	missing := map[string]string{} // object id → a path it appears at
	for _, t := range trees {
		for _, e := range t {
			if s.blobs[e.hash] == nil {
				missing[e.hash] = e.path
			}
		}
	}
	var mu sync.Mutex
	err := s.eachBlob(context.Background(), slices.Collect(maps.Keys(missing)),
		func(_ string, size int64) (bool, error) { return size >= 0 && size <= maxBlobSize, nil },
		func(hash string, src []byte) {
			p := missing[hash]
			fi := analyzeSrc(p, languageOf(p), src)
			mu.Lock()
			s.blobs[hash] = &fi
			mu.Unlock()
		})
	if err != nil {
		return make([][]treeFile, len(revs)) // partial contents would look like drift
	}
	return trees
}

func (s *Scanner) structureOf(entries []treeFile, conts []*container, cur map[string]*fileInfo, dirComp map[string]*model.Component) *structure {
	st := &structure{}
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
		base := s.blobs[e.hash]
		if base == nil {
			continue
		}
		st.blobs = append(st.blobs, e.hash)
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
	r.resolve()
	st.relations = r.relations()
	for id := range present {
		st.components = append(st.components, id)
	}
	for _, e := range r.externals() {
		st.externals = append(st.externals, e.ID)
	}
	sort.Strings(st.components)
	return st
}

// eachBlob streams git objects through one `git cat-file --batch`. admit sees
// each object in order, with size -1 when it is missing, and decides whether
// to read it; use then receives the contents, concurrently.
func (s *Scanner) eachBlob(ctx context.Context, hashes []string, admit func(hash string, size int64) (bool, error), use func(hash string, src []byte)) error {
	if len(hashes) == 0 {
		return nil
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "-C", s.Root, "cat-file", "--batch")
	cmd.Stdin = strings.NewReader(strings.Join(hashes, "\n") + "\n")
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}

	type blob struct {
		hash string
		src  []byte
	}
	blobs := make(chan blob)
	var wg sync.WaitGroup
	for range min(len(hashes), runtime.GOMAXPROCS(0)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for b := range blobs {
				use(b.hash, b.src)
			}
		}()
	}
	rd := bufio.NewReaderSize(stdout, 64<<10)
	read := func(hash string) error {
		header, err := rd.ReadString('\n')
		if err != nil {
			return err
		}
		f := strings.Fields(header) // "<hash> blob <size>", or "<hash> missing"
		size := int64(-1)
		if len(f) == 3 && f[0] == hash && f[1] == "blob" {
			if size, err = strconv.ParseInt(f[2], 10, 64); err != nil || size < 0 {
				return errors.New("Git returned an invalid object size")
			}
		} else if len(f) != 2 {
			return errors.New("Git returned an unreadable object")
		}
		ok, err := admit(hash, size)
		if err != nil || size < 0 {
			return err
		}
		if !ok {
			_, err := io.CopyN(io.Discard, rd, size+1)
			return err
		}
		src := make([]byte, size+1) // with the trailing newline
		if _, err := io.ReadFull(rd, src); err != nil {
			return err
		}
		blobs <- blob{hash, src[:size]}
		return nil
	}
	for _, hash := range hashes {
		if err = read(hash); err != nil {
			break
		}
	}
	close(blobs)
	wg.Wait()
	if err != nil {
		cancel()
		cmd.Wait()
		return err
	}
	return cmd.Wait()
}
