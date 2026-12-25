package scan

import (
	"fmt"
	"reflect"
	"slices"
	"testing"
)

func files(paths ...string) []*fileInfo {
	var out []*fileInfo
	for _, p := range paths {
		out = append(out, &fileInfo{Path: p, LOC: 100})
	}
	return out
}

func names(fs []*fileInfo) []string {
	_, n, _ := groupFiles(fs, func(f *fileInfo) string { return f.Path })
	return n
}

func TestGroupSplitsDominantDirectories(t *testing.T) {
	got := names(files(
		"cmd/carta/main.go",
		"internal/scan/a.go", "internal/scan/b.go",
		"internal/model/m.go", "internal/server/s.go", "internal/export/e.go",
	))
	want := []string{"cmd/carta", "internal/export", "internal/model", "internal/scan", "internal/server"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("groups = %q, want %q", got, want)
	}
}

func TestGroupCollapsesWrapperDirectories(t *testing.T) {
	got := names(files("src/pkg/__init__.py", "src/pkg/api/a.py", "src/pkg/db/d.py"))
	want := []string{"pkg", "api", "db"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("groups = %q, want %q", got, want)
	}
}

func TestGroupKeepsTestTreesWhole(t *testing.T) {
	fs := files("app/a.py", "tests/unit/a.py", "tests/unit/b.py", "tests/e2e/c.py", "tests/e2e/d.py", "tests/perf/e.py")
	got := names(fs)
	want := []string{"app", "tests"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("groups = %q, want %q", got, want)
	}
}

func TestGroupSplitsDominantDirectoryWithManyChildren(t *testing.T) {
	paths := []string{"cmd/main.go", "api/api.go", "internal/doc.go"}
	for i := range 30 {
		dir := fmt.Sprintf("internal/pkg%02d", i)
		for j := 0; j <= i; j++ { // pkg29 is the largest
			paths = append(paths, fmt.Sprintf("%s/f%02d.go", dir, j))
		}
	}
	got := names(files(paths...))
	if len(got) != maxComponents {
		t.Fatalf("groups = %d, want %d: %q", len(got), maxComponents, got)
	}
	if !slices.Contains(got, "internal/pkg29") || slices.Contains(got, "internal/pkg00") {
		t.Errorf("the largest packages should stand alone and the smallest be folded: %q", got)
	}
	groups, ns, _ := groupFiles(files(paths...), func(f *fileInfo) string { return f.Path })
	total := 0
	for i, g := range groups {
		total += len(g)
		if ns[i] == "internal" && len(g) < 2 {
			t.Errorf("internal should hold its own file and the folded packages, got %d", len(g))
		}
	}
	if total != len(paths) {
		t.Errorf("grouped %d files, want %d", total, len(paths))
	}
}
