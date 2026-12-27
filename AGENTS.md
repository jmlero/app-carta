# AGENTS.md

Carta helps people see what agents changed in a local repository. Keep the architecture map
central and make details available on demand. See [the vision](docs/VISION.md) for product
intent, [README.md](README.md) for user workflows and [docs/TODO.md](docs/TODO.md) for work history.

<!--as:rules-->
Project rules: read and follow @.agents/rules.md before starting any task.
<!--/as:rules-->

## Run locally

Use Go 1.24+ and Git. The viewer tests use Node 18+ with no packages. Run from the repository root.

```sh
go run ./cmd/carta summary --since 7d .
CARTA_WEB_DIR=internal/server/web go run ./cmd/carta serve .  # reload after editing the viewer
go run ./cmd/carta serve --projects ..                      # switch between sibling projects
go run ./cmd/carta export html . -o carta.html              # open the embedded viewer offline
```

The live server prints its loopback URL. `CARTA_WEB_DIR` only changes the live server.
Rebuild or rerun the export after editing embedded assets.

## Code and data flow

- `cmd/carta` handles CLI arguments, serving and exports. Keep analysis independent of the UI.
- `internal/model` defines the JSON contract shared by all renderers. Preserve empty arrays where
  consumers iterate them. A missing `git` and an empty `git.commits` have different meanings.
- `internal/scan` builds the model. Start with `scan.go`, then `files.go` (listing and cache), `manifest.go` (containers),
  `group.go` (components), `lang.go` (LOC and imports), `resolve.go` (relations and external systems),
  and `known.go` (detection tables). Extend the tables before adding special cases.
- `internal/gitstat` reads history and uncommitted work. Count physical lines for Git changes and
  exclude blank and comment-only lines from LOC. Cached commits are shared across rescans.
- `internal/scan/baseline.go` maps history onto today's components for drift. `versions.go` builds
  independent snapshots for comparisons. Keep Git reads local and leave the checkout untouched.
- `internal/export` renders the model as text (`summary.go`), LikeC4 (`likec4.go`), and computes activity
  and architecture diffs.
- `internal/server` embeds `web/`, builds standalone HTML and serves `/api/model`, `/api/versions`
  and `/api/compare`. `projects.go` lists `/api/projects` and scopes requests to a project per tab.

## Implementation and verification

- Standard library only, in Go and in the viewer (no npm, no bundler, no CDN). The binary must work offline.
- Keep a single `app.js` and `style.css`. Define colors with CSS variables for both themes. Render
  repository strings with `textContent` or `esc()` and keep keyboard navigation usable.
- Start with a failing test beside the change. Reuse the temporary repository helpers in
  `internal/scan/scan_test.go` and the viewer harness in `internal/server/web_test.cjs`.
- Run focused tests first, then the relevant checks below. CLI tests bind temporary local ports.

```sh
go build ./... && go vet ./...
go test ./...                         # use go test -race ./... for caches or concurrent work
node --test internal/server/web_test.cjs
git diff --check
```

For UI changes check `?theme=light` and `?theme=dark` at laptop and desktop sizes
(for example 1366 × 768 and 1920 × 1080). Phone and mobile layouts are outside the project scope.
Exercise the affected workflow in the live viewer and standalone export where supported. For
activity changes include a quiet Git repository and uncommitted edits. For project switching
or comparisons verify that late responses cannot replace the current selection.

For container or mount changes, run the integration test with a freshly built image.

```sh
podman build -t localhost/carta:check .
node scripts/podman-smoke.cjs localhost/carta:check
```
