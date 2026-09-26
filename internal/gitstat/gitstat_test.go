package gitstat

import "testing"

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
