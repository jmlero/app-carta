package gitstat

import (
	"testing"
	"time"

	"github.com/jmlero/app-carta/internal/model"
)

func TestCachedHistoryFollowsMovingCutoff(t *testing.T) {
	cutoff := time.Unix(1000, 0)
	c := Collector{key: "abc|7", commits: []model.Commit{
		{Hash: "old", Time: cutoff.Add(-time.Second)},
		{Hash: "included", Time: cutoff},
	}}
	first, err := c.history("", "abc", 7, cutoff.Add(-time.Minute), nil, nil)
	if err != nil || len(first) != 2 {
		t.Fatalf("first scan: %v, %v", first, err)
	}
	next, err := c.history("", "abc", 7, cutoff, nil, nil)
	if err != nil || len(next) != 1 || next[0].Hash != "included" {
		t.Fatalf("second scan kept expired activity: %v, %v", next, err)
	}
	if first[0].Hash != "old" {
		t.Fatal("rescan modified the earlier result")
	}
}

func TestRenamedPath(t *testing.T) {
	cases := map[string]string{
		"src/a.go":              "src/a.go",
		"src/{old => new}/f.go": "src/new/f.go",
		"src/{ => sub}/f.go":    "src/sub/f.go",
		"src/{sub => }/f.go":    "src/f.go",
		"old.go => new.go":      "new.go",
		"pkg/{a.ts => b.ts}":    "pkg/b.ts",
	}
	for in, want := range cases {
		if got := renamedPath(in); got != want {
			t.Errorf("renamedPath(%q) = %q, want %q", in, got, want)
		}
	}
}
