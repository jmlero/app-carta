# app-carta

**A C4 map of your repository, and what changed in it.** When agents write most of the code, you need a
high-level view of the project: what it is made of, where the work is happening, and how the
architecture is shifting. `carta` reads a local repository (TypeScript/JavaScript, Go, Python), draws it
as a walkable [C4](https://c4model.com) map, and overlays the lines added, the commits, and who (or which
agent) wrote them.

![System view: containers, external systems, and activity from the last 7 days](docs/images/carta-system-view.png)

- **Visual first.** A live browser map you can zoom from system → containers → components → files.
- **Simplicity first.** One Go binary, no dependencies, no configuration, no account. Runs offline.
- **Keeps track of agents.** Commits co-authored by Claude, Codex, Copilot, Cursor, and others are
  detected from `Co-authored-by` trailers, so you can see how much of the code agents wrote.
- **Architecture drift.** New components, new dependencies (green arrows), and removed dependencies
  since the start of the time window, reconstructed from git history.
- **UI independent.** The scanner produces a plain JSON model; the web map, the terminal summary, and
  the [LikeC4](https://likec4.dev) export are just renderers of it.

## Install

```sh
go install github.com/jmlero/app-carta/cmd/carta@latest
# or, from a checkout
go build -o carta ./cmd/carta
```

Requires Go 1.24+ to build and `git` on the `PATH` at runtime (for activity; the map works without it).

## Use

```sh
carta                      # map the current directory at http://127.0.0.1:4848 (live)
carta serve ../other-repo --open
carta summary --since 7d   # the same overview in the terminal
carta json > model.json    # the model, for other tools and agents
carta export likec4 -o architecture.c4
carta export html -o carta.html   # one self-contained file with the model embedded
```

The map rescans while it is open: save a file, commit, or let an agent work, and the view updates within
a few seconds. Pick the activity window at the top right: **Uncommitted**, **24h**, **7d**, **30d**, **90d**.

| On the map | Meaning |
| --- | --- |
| Blue tint and bar under a box | Lines added in the window (the bar compares siblings) |
| `+120 −30` | Lines added and deleted in the window |
| Orange dot | Uncommitted changes right now |
| `NEW` badge | The element did not exist at the start of the window |
| Green arrow | A dependency added during the window |
| Dashed box | Outside the current scope (another container, or an external system) |
| Dashed arrow (on hover) | A dependency implied by a longer path; hidden to keep the map readable |

Click an element to see its stats, commits, hotspots, and dependencies in the side panel. Double-click
(or **Open**) to zoom in. Click a commit to outline everything it touched. `Esc` goes back up.

Use **Find in project** (`/` or `⌘/Ctrl K`) to jump to a component, file, or external system.
The inspector's **Overview** shows size, active components, and dependencies; **Activity** shows
commits and architecture changes for the selected period. The daily chart follows the same period,
including a separate view of uncommitted changes. The map chooses a horizontal or vertical layout to
fit the available space. The workspace is designed for desktop and laptop browsers, with the map
and inspector kept side by side and the map controls always in view.

![Container view: components of the API, with a new component and a new dependency](docs/images/carta-container-view.png)

## How the code becomes C4

| C4 level | Detected from |
| --- | --- |
| Software system | The repository |
| Container | Each directory with a manifest: `go.mod`, `package.json`, `pyproject.toml`, `setup.py`, `requirements.txt`. Sources outside any manifest form a container named after the repository. Technology comes from the framework it declares or imports (React, Next.js, Express, chi, Cobra, FastAPI, …). |
| Component | Directories inside a container. carta starts at the top-level directories and keeps splitting the largest one until the container reads as 6–24 comparable parts. Wrapper directories like `src/` are skipped; test and docs trees are never split and are drawn muted. |
| Code | The files of a component, as a treemap sized by lines of code. |
| Relationships | Imports, resolved per language: Go module paths, relative TS/JS imports, `tsconfig` path aliases, npm workspace packages, Python absolute and relative imports. |
| External systems | Well-known client libraries: PostgreSQL, MySQL, SQLite, MongoDB, Redis, Kafka, RabbitMQ, S3, AWS, GCP, Azure, Stripe, Anthropic, OpenAI, GitHub, Slack, Sentry, and others. |

Lines of code exclude blank and comment-only lines. Paths ignored by `.gitignore`, plus `node_modules`,
`vendor`, `dist`, virtualenvs and similar directories, are skipped.

## The model

`carta json` prints the contract every renderer uses (see `internal/model/model.go`):

- `containers[] → components[] → files[]` with LOC, test LOC, and language breakdown
- `externals[]` and `relations[]` (component → component, container, or external, weighted by import count)
- `git.commits[]`: the last 90 days (configurable with `--days`) plus the uncommitted working tree, each with per-file
  added/deleted lines, the component it maps to, and the detected coding agent
- `baselines[]`: the architecture at the start of each window, expressed in today's components, for drift

## Limitations

This is a proof of concept. Import resolution is heuristic (regular expressions for TS/JS and Python, the Go parser for Go),
dynamic imports and runtime wiring are invisible, and external systems are only found through known client libraries.
Agent detection relies on commit authors and `Co-authored-by` trailers.

## Development

```sh
go test ./...
node --test internal/server/web_test.cjs  # viewer behavior; Node 18+, no packages
CARTA_WEB_DIR=internal/server/web go run ./cmd/carta serve .   # edit the viewer without rebuilding
```

The viewer is plain HTML, CSS and JavaScript in `internal/server/web/`, embedded into the binary. See
[AGENTS.md](AGENTS.md) for the layout of the code.
