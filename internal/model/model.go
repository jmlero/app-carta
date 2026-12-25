// Package model is the UI-independent contract of app-carta: a C4 view of a
// repository (system → containers → components → files) plus the git
// activity that touched it. Every renderer (web, terminal, LikeC4) consumes
// this model and nothing else.
package model

import "time"

const Version = 1

type Model struct {
	Version     int          `json:"version"`
	GeneratedAt time.Time    `json:"generatedAt"`
	Root        string       `json:"root"`
	System      System       `json:"system"`
	Totals      Stats        `json:"totals"`
	Containers  []*Container `json:"containers"`
	Externals   []*External  `json:"externals"`
	Relations   []Relation   `json:"relations"`
	Git         *Git         `json:"git,omitempty"`
	Baselines   []Baseline   `json:"baselines,omitempty"`
}

type System struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type Stats struct {
	Files     int            `json:"files"`
	LOC       int            `json:"loc"`
	TestLOC   int            `json:"testLoc"`
	Languages map[string]int `json:"languages"` // LOC per language
}

// Container is a deployable or buildable unit, detected from a manifest
// (go.mod, package.json, pyproject.toml, ...).
type Container struct {
	ID           string       `json:"id"`
	Name         string       `json:"name"`
	Path         string       `json:"path"`
	Kind         string       `json:"kind"`       // go-module | node-package | python-project | directory
	Language     string       `json:"language"`   // dominant language
	Technology   string       `json:"technology"` // e.g. "TypeScript · React"
	Shape        string       `json:"shape"`      // web | service | cli | app | library
	Stats        Stats        `json:"stats"`
	Components   []*Component `json:"components"`
	Dependencies []string     `json:"dependencies"` // declared third-party libraries
}

// Component is a cohesive group of source files inside a container: a
// package or directory subtree.
type Component struct {
	ID       string  `json:"id"`
	Name     string  `json:"name"`
	Path     string  `json:"path"` // repo-relative directory
	Language string  `json:"language"`
	Role     string  `json:"role,omitempty"` // "test" or "docs" for supporting code; empty for product code
	Stats    Stats   `json:"stats"`
	Files    []*File `json:"files"`
}

type File struct {
	Path     string `json:"path"` // repo-relative
	Language string `json:"language"`
	LOC      int    `json:"loc"`
	Test     bool   `json:"test,omitempty"`
}

// External is a system outside the repository that the code talks to,
// inferred from well-known client libraries (databases, queues, APIs).
type External struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	Kind      string   `json:"kind"` // database | queue | system
	Libraries []string `json:"libraries"`
}

// Relation is a dependency between two elements. From is always a component;
// To is a component, a container (a package imported as a whole) or an
// external. Weight is the number of import sites, Tests how many of those are
// in test files.
type Relation struct {
	From   string `json:"from"`
	To     string `json:"to"`
	Weight int    `json:"weight"`
	Tests  int    `json:"tests,omitempty"`
}

// Baseline is the structure of the code at the start of an activity window,
// expressed in today's components, so the two can be compared: components
// missing from it are new, relations missing from it were added.
type Baseline struct {
	Window     string     `json:"window"` // now | 1d | 7d | 30d | 90d
	Rev        string     `json:"rev"`    // empty when the repository is younger than the window
	Time       time.Time  `json:"time"`
	Components []string   `json:"components"` // components that already had files
	Externals  []string   `json:"externals"`
	Relations  []Relation `json:"relations"`
}

type Git struct {
	Branch  string    `json:"branch"`
	Head    string    `json:"head"`
	Since   time.Time `json:"since"`
	Commits []Commit  `json:"commits"` // newest first; a worktree pseudo-commit comes first when dirty
}

type Commit struct {
	Hash     string    `json:"hash"`
	Time     time.Time `json:"time"`
	Author   string    `json:"author"`
	Subject  string    `json:"subject"`
	Agent    string    `json:"agent,omitempty"` // coding agent detected from author or Co-authored-by
	Worktree bool      `json:"worktree,omitempty"`
	Changes  []Change  `json:"changes"`
}

type Change struct {
	Path      string `json:"path"`
	Component string `json:"component,omitempty"`
	Added     int    `json:"added"`
	Deleted   int    `json:"deleted"`
	New       bool   `json:"new,omitempty"`
}

// Revision identifies an immutable commit resolved from a local Git ref.
type Revision struct {
	Ref     string    `json:"ref"`
	Hash    string    `json:"hash"`
	Subject string    `json:"subject"`
	Time    time.Time `json:"time"`
}

type Versions struct {
	Refs    []Revision `json:"refs"`
	Commits []Revision `json:"commits"`
}

type Snapshot struct {
	Revision Revision `json:"revision"`
	Model    *Model   `json:"model"`
}

// Comparison contains two full architectures, including elements that no
// longer exist, and source-file changes between their exact commits.
type Comparison struct {
	From  Snapshot     `json:"from"`
	To    Snapshot     `json:"to"`
	Files []FileChange `json:"files"`
}

type FileChange struct {
	Path   string `json:"path"`
	Status string `json:"status"` // added | removed | modified
}
