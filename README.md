# app-carta

**A C4 map of your repository, and what changed in it.** When agents write most of the code, you need a
high-level view of the project: what it is made of, where the work is happening, and how the
architecture is shifting. `carta` reads a local repository (TypeScript/JavaScript, Svelte, Vue, Go, Python), draws it
as a walkable [C4](https://c4model.com) map, and overlays the lines added, the commits, and who (or which
agent) wrote them.

![carta mapping its own repository: components, dependencies, and activity from the last 90 days](docs/images/carta-map.png)

- **Visual first.** A live browser map you can zoom from system → containers → components → files.
- **Review changed files.** See which paths changed most, filter them by name or folder, and open
  a file on the map. This also works in a standalone HTML export.
- **Simplicity first.** One Go binary, no dependencies, no configuration, no account. Runs offline.
- **Keeps track of agents.** Commits co-authored by Claude, Codex, Copilot, Cursor, and others are
  detected from `Co-authored-by` trailers, so you can see how much of the code agents wrote.
- **Architecture drift.** New components, new dependencies (green arrows), and removed dependencies
  since the start of the time window, reconstructed from git history.
- **Dependency cycles.** Groups of components that depend on each other are listed and can be
  highlighted on the map. Imports made only by tests do not count.
- **Compare Git versions.** Choose two commits, tags, or branches to compare architecture, files,
  and metrics, and explore the map at either version.
- **UI independent.** The scanner produces a plain JSON model; the web map, the terminal summary, and
  the [LikeC4](https://likec4.dev) export are just renderers of it.

## Install

```sh
go install github.com/jmlero/app-carta/cmd/carta@latest
# or, from a checkout
go build -o carta ./cmd/carta
```

Requires Go 1.24+ to build and `git` on the `PATH` at runtime (for activity; the map works without it).

## Run with Podman

Build one image from this checkout, then mount the parent folder containing your local projects:

```sh
podman build -t localhost/carta:latest .
podman run -d --name carta --read-only --userns=keep-id \
  --cap-drop=ALL --security-opt=no-new-privileges \
  -p 127.0.0.1:4848:4848 \
  -v "$HOME/personal/github:/projects:ro" \
  localhost/carta:latest
```

Open **http://127.0.0.1:4848** and choose a repository from **Project**. Each immediate, non-hidden
folder inside the mounted parent is available; linked folders are excluded. Switch projects in the
browser while the same container keeps running. Each browser tab can explore a different project,
including its own Git comparisons. Reload the page after adding a new project folder.

Replace `$HOME/personal/github` with your projects' parent folder. The mount is read-only, including
Git data; edits made on your computer still appear in the live viewer. Mount the complete repository
with its `.git` directory for history and comparisons. Git worktrees whose `.git` file points outside
the mounted folder need the referenced Git directory mounted at the path recorded in that file.
On Linux with SELinux, use `:ro,z` for the volume if its labels prevent access. Podman's
[volume options](https://docs.podman.io/en/latest/markdown/podman-run.1.html#volume-v-source-volume-host-dir-container-dir-options)
describe read-only mounts and shared labels.

The image includes Carta, the embedded viewer, and Git. It builds with Go 1.27.1 and runs as a
non-root user. Git trusts repositories under `/projects` so mounted folders with a different owner
retain their history. Source code and Git history stay in the mounted folder, outside the image.

```sh
podman stop carta
podman start carta                 # reuse the same container and mount
podman logs carta
```

You can also serve a parent folder without a container:

```sh
carta serve --projects "$HOME/personal/github"
```

Ordinary `carta serve [path]` continues to serve one project. `--host` controls the listen address
(default `127.0.0.1`); the image binds `0.0.0.0` inside the container and the command above publishes
the port on your computer's loopback interface.

## Use

```sh
carta                      # map the current directory at http://127.0.0.1:4848 (live)
carta serve ../other-repo --open
carta summary --since 7d   # the same overview in the terminal
carta json > model.json    # the model, for other tools and agents
carta export likec4 -o architecture.c4
carta export html -o carta.html   # one self-contained file with the model embedded
```

The live viewer checks for project changes about every 30 seconds, and as soon as you return to its tab. Save a file, commit, or let an agent
work, and the map updates at the next check. Pick an activity window at the top right from
**Uncommitted**, **24h**, **7d**, **30d**, or **90d**. If you limit history with `--days`, Carta
only offers periods the scan covers. Outside Git, the overview shows source metrics and dependencies.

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
The map chooses a horizontal or vertical layout to fit the available space. As you zoom out,
it prioritizes names and line counts, then shows names alone. The workspace keeps the map and
inspector side by side in desktop and laptop browsers.

### Review recent work

1. Pick a period. Choose **Uncommitted** to isolate staged, unstaged and untracked source changes.
2. Select a component or container to narrow the review. The inspector's **Overview** shows size,
   active components and dependencies.
3. Open **Changed files**. Each path appears once, ranked by lines added plus lines deleted.
   The counts include local edits. Filter by part of a path to highlight matches on the map.
   Select a file to open its treemap and history. **Off map** marks a path absent from the current
   scan, such as a deleted file.
4. Open **Activity** to see who added lines, recent commits and architecture changes. Each commit
   row counts only the files and lines in the selection. Open a commit to see all its source changes.

Press **Compare Git versions** in the live viewer, choose **From** and **To**, and press **Compare**.
Use a commit hash, tag, branch, or revision such as `HEAD~1`; suggestions include the latest 200
commits and up to 1,000 local refs. Carta reads the selected commits directly from local Git objects.
It does not check out another branch, change your working tree, run project code, or fetch a remote.

The comparison shows before/after LOC, test LOC, file counts, containers, components, dependencies,
and external systems, plus lists of added, removed, and modified elements. Test LOC measures the
amount of test source code, not execution coverage. **From map** and **To map** switch snapshots;
select a change to inspect its version. **Back to live project** returns to the latest scan. Live
refreshes continue every 30 seconds without replacing the selected comparison. Git comparisons
require the running server and are unavailable in standalone HTML exports.

![Files of one component, sized by lines of code and tinted by recent changes, in the dark theme](docs/images/carta-files.png)

## How the code becomes C4

| C4 level | Detected from |
| --- | --- |
| Software system | The repository |
| Container | Each directory with a manifest: `go.mod`, `package.json`, `pyproject.toml`, `setup.py`, `requirements.txt`. Sources outside any manifest form a container named after the repository. Technology comes from the framework it declares or imports (React, Next.js, Express, chi, Cobra, FastAPI, …). |
| Component | Directories inside a container. carta starts at the top-level directories and keeps splitting the largest one until the container reads as 6–24 comparable parts. When a very wide directory dominates, its largest subdirectories stand alone and the smallest stay together. Wrapper directories like `src/` are skipped; test and docs trees are never split and are drawn muted. |
| Code | The files of a component, as a treemap sized by lines of code. |
| Relationships | Imports, resolved per language: Go module paths, relative TS/JS imports, `tsconfig` path aliases, SvelteKit's `$lib`, npm workspace packages, Python absolute and relative imports. |
| External systems | Well-known client libraries: PostgreSQL, MySQL, SQLite, MongoDB, Redis, Kafka, RabbitMQ, S3, AWS, GCP, Azure, Stripe, Anthropic, OpenAI, GitHub, Slack, Sentry, and others. A generic SQL client (`database/sql`, an ORM) counts as the one engine its container uses, when there is only one. |

Lines of code exclude blank and comment-only lines. Paths ignored by `.gitignore`, plus `node_modules`,
`vendor`, `dist`, virtualenvs and similar directories, are skipped.

## The model

`carta json` prints the contract every renderer uses (see `internal/model/model.go`):

- `containers[] → components[] → files[]` with LOC, test LOC, and language breakdown
- `externals[]` and `relations[]` (component → component, container, or external, weighted by import count, with `tests` counting the imports made by test files)
- `git.commits[]`: the last 90 days (configurable with `--days`) plus the uncommitted working tree, each with per-file
  added/deleted lines, the component it maps to, and the detected coding agent
- `baselines[]`: the architecture at the start of each window, expressed in today's components, for drift

## Limitations

This is a proof of concept. Import resolution is heuristic (regular expressions for TS/JS, Svelte, Vue, and Python, the Go parser for Go),
dynamic imports and runtime wiring are invisible, and external systems are only found through known client libraries.
Agent detection relies on commit authors and `Co-authored-by` trailers.

Git version comparisons are bounded to 20,000 supported source files, 16 MiB per analyzed file, and
256 MiB of analyzed file contents per version. Carta shows an error when a selected version exceeds
these limits; the current project map remains available. Files and architecture are matched by
path, so moves appear as removals and additions. Automatic component grouping can also change as
the distribution of files changes.

## Development

```sh
go test ./...
node --test internal/server/web_test.cjs  # viewer behavior; Node 18+, no packages
node scripts/podman-smoke.cjs            # integration; build the Podman image first
CARTA_WEB_DIR=internal/server/web go run ./cmd/carta serve .   # edit the viewer without rebuilding
```

The viewer is plain HTML, CSS and JavaScript in `internal/server/web/`, embedded into the binary. See
[AGENTS.md](AGENTS.md) for the layout of the code.
Requested work and its completion checklist are recorded in [docs/TODO.md](docs/TODO.md).
