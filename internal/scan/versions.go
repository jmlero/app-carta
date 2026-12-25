package scan

import (
	"bytes"
	"context"
	"errors"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jmlero/app-carta/internal/model"
)

var (
	ErrInvalidRevision    = errors.New("choose an existing local commit, tag, or branch")
	ErrNoGitHistory       = errors.New("this project has no local Git commits to compare")
	ErrComparisonTooLarge = errors.New("comparison exceeds the history limit (20,000 source files, 16 MiB per file, or 256 MiB per version)")
)

// Versions offers bounded suggestions; Compare also accepts older commit hashes
// and refs absent from the suggestions. No remote is contacted.
func (s *Scanner) Versions(ctx context.Context) (result *model.Versions, err error) {
	defer func() {
		if ctx.Err() != nil {
			result, err = nil, ctx.Err()
		}
	}()
	o, err := exec.CommandContext(ctx, "git", "-C", s.Root, "log", "--all", "-200", "--format=%H%x00%ct%x00%s").Output()
	if err != nil || len(o) == 0 {
		return nil, ErrNoGitHistory
	}
	v := &model.Versions{Refs: []model.Revision{}, Commits: []model.Revision{}}
	for _, line := range strings.Split(strings.TrimSpace(string(o)), "\n") {
		if rev, err := parseRevision(line); err == nil {
			v.Commits = append(v.Commits, rev)
		}
	}
	o, err = exec.CommandContext(ctx, "git", "-C", s.Root, "for-each-ref", "--sort=refname", "--count=1000",
		"--format=%(refname)%00%(objecttype)%00%(objectname)%00%(*objecttype)%00%(*objectname)", "refs/heads", "refs/tags", "refs/remotes").Output()
	if err != nil {
		return nil, err
	}
	for _, line := range strings.Split(strings.TrimSpace(string(o)), "\n") {
		f := strings.Split(line, "\x00")
		if len(f) != 5 {
			continue
		}
		hash := f[2]
		if f[1] != "commit" {
			if f[3] != "commit" {
				continue
			}
			hash = f[4]
		}
		v.Refs = append(v.Refs, model.Revision{Ref: f[0], Hash: hash})
	}
	return v, nil
}

func parseRevision(line string) (model.Revision, error) {
	f := strings.SplitN(strings.TrimSuffix(line, "\n"), "\x00", 3)
	if len(f) != 3 {
		return model.Revision{}, ErrInvalidRevision
	}
	ts, err := strconv.ParseInt(f[1], 10, 64)
	if err != nil {
		return model.Revision{}, err
	}
	return model.Revision{Hash: f[0], Time: time.Unix(ts, 0).UTC(), Subject: f[2]}, nil
}

func (s *Scanner) revision(ctx context.Context, ref string) (model.Revision, error) {
	if ref == "" || len(ref) > 1024 || strings.HasPrefix(ref, "-") || strings.IndexFunc(ref, func(r rune) bool { return r < 32 || r == 127 }) >= 0 {
		return model.Revision{}, ErrInvalidRevision
	}
	o, err := exec.CommandContext(ctx, "git", "-C", s.Root, "rev-parse", "--verify", "--end-of-options", ref+"^{commit}").Output()
	if err != nil {
		return model.Revision{}, ErrInvalidRevision
	}
	hash := strings.TrimSpace(string(o))
	// Only a resolved object id reaches commands that read the repository.
	if len(hash) != 40 && len(hash) != 64 {
		return model.Revision{}, ErrInvalidRevision
	}
	for _, c := range hash {
		if !strings.ContainsRune("0123456789abcdef", c) {
			return model.Revision{}, ErrInvalidRevision
		}
	}
	o, err = exec.CommandContext(ctx, "git", "-C", s.Root, "show", "-s", "--format=%H%x00%ct%x00%s", hash).Output()
	if err != nil {
		return model.Revision{}, err
	}
	rev, err := parseRevision(string(o))
	rev.Ref = ref
	return rev, err
}

// Compare resolves both refs before reading either snapshot. Snapshots are
// request-scoped, so exploring many versions does not grow a history cache.
func (s *Scanner) Compare(ctx context.Context, from, to string) (result *model.Comparison, err error) {
	defer func() {
		if ctx.Err() != nil {
			result, err = nil, ctx.Err()
		}
	}()
	a, err := s.revision(ctx, from)
	if err != nil {
		return nil, err
	}
	b, err := s.revision(ctx, to)
	if err != nil {
		return nil, err
	}
	before, err := s.snapshot(ctx, a.Hash)
	if err != nil {
		return nil, err
	}
	after := before
	if a.Hash != b.Hash {
		after, err = s.snapshot(ctx, b.Hash)
		if err != nil {
			return nil, err
		}
	}
	c := &model.Comparison{From: model.Snapshot{Revision: a, Model: before}, To: model.Snapshot{Revision: b, Model: after}, Files: []model.FileChange{}}
	if a.Hash == b.Hash {
		return c, nil
	}
	o, err := exec.CommandContext(ctx, "git", "-C", s.Root, "diff", "--no-ext-diff", "--no-textconv", "--no-renames", "--name-status", "-z", "--relative", a.Hash, b.Hash, "--", ".").Output()
	if err != nil {
		return nil, err
	}
	paths := map[string]uint8{}
	for side, m := range []*model.Model{before, after} {
		for _, cont := range m.Containers {
			for _, comp := range cont.Components {
				for _, f := range comp.Files {
					paths[f.Path] |= 1 << side
				}
			}
		}
	}
	records := bytes.Split(o, []byte{0})
	for i := 0; i+1 < len(records); i += 2 {
		p := string(records[i+1])
		if paths[p] == 0 {
			continue
		}
		status := "modified"
		switch paths[p] {
		case 2:
			status = "added"
		case 1:
			status = "removed"
		}
		c.Files = append(c.Files, model.FileChange{Path: p, Status: status})
	}
	return c, nil
}

type treeFile struct{ hash, path string }

// regularBlob tells files from symlinks and submodules in ls-tree fields
// (mode, type, object).
func regularBlob(f []string) bool {
	return f[1] == "blob" && (f[0] == "100644" || f[0] == "100755")
}

func (s *Scanner) snapshot(ctx context.Context, hash string) (*model.Model, error) {
	prefixOut, err := exec.CommandContext(ctx, "git", "-C", s.Root, "rev-parse", "--show-prefix").Output()
	if err != nil {
		return nil, err
	}
	prefix := strings.TrimSuffix(string(prefixOut), "\n")
	args := []string{"-C", s.Root, "ls-tree", "-r", "-z", "--full-tree", hash}
	if prefix != "" {
		args = append(args, "--", prefix)
	}
	o, err := exec.CommandContext(ctx, "git", args...).Output()
	if err != nil {
		return nil, err
	}
	var entries []treeFile
	sources := 0
	for _, record := range bytes.Split(o, []byte{0}) {
		meta, p, ok := strings.Cut(string(record), "\t")
		fields := strings.Fields(meta)
		if !ok || len(fields) != 3 || !regularBlob(fields) || !strings.HasPrefix(p, prefix) {
			continue
		}
		p = strings.TrimPrefix(p, prefix)
		if !relevant(p) {
			continue
		}
		entries = append(entries, treeFile{hash: fields[2], path: p})
		if languageOf(p) != "" {
			sources++
		}
	}
	if sources > maxBaselineFiles {
		return nil, ErrComparisonTooLarge
	}
	infos, raw, err := s.snapshotFiles(ctx, entries)
	if err != nil {
		return nil, err
	}
	paths := make([]string, 0, len(entries))
	for _, entry := range entries {
		paths = append(paths, entry.path)
	}
	m, _, _, _ := s.buildModel(paths, func(p string) []byte { return raw[p] }, func(p, lang string) *fileInfo { return infos[p] })
	m.Root = "" // Git snapshots need no local filesystem path in the API.
	return m, nil
}

// snapshotFiles streams one blob at a time. Only manifests and analysed file
// information are retained, never a buffer containing a whole revision.
func (s *Scanner) snapshotFiles(ctx context.Context, entries []treeFile) (map[string]*fileInfo, map[string][]byte, error) {
	byHash := map[string][]string{}
	for _, entry := range entries {
		byHash[entry.hash] = append(byHash[entry.hash], entry.path)
	}
	var hashes []string
	for hash := range byHash {
		hashes = append(hashes, hash)
	}
	sort.Strings(hashes)
	infos, raw := map[string]*fileInfo{}, map[string][]byte{}
	total := int64(0)
	var mu sync.Mutex
	err := s.eachBlob(ctx, hashes, func(hash string, size int64) (bool, error) {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		if size < 0 {
			return false, errors.New("Git snapshot contains an unreadable object")
		}
		total += size * int64(len(byHash[hash]))
		if size > maxBlobSize || total > 256<<20 {
			return false, ErrComparisonTooLarge
		}
		return true, nil
	}, func(hash string, src []byte) {
		for _, p := range byHash[hash] {
			if lang := languageOf(p); lang != "" {
				fi := analyzeSrc(p, lang, src)
				mu.Lock()
				infos[p] = &fi
				mu.Unlock()
			}
			if isManifest(p) {
				mu.Lock()
				raw[p] = src
				mu.Unlock()
			}
		}
	})
	if err != nil {
		return nil, nil, err
	}
	return infos, raw, nil
}
