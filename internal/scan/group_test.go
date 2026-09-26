package scan

import (
	"reflect"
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
