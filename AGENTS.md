# AGENTS.md

Guidance for coding agents working on app-carta. Product intent lives in [docs/VISION.md](docs/VISION.md):
simplicity first, visual first, keep track of an agent-written project at a high level.

## Commands

```sh
go build ./... && go vet ./...
go test ./...
go run ./cmd/carta summary .          # text overview of this repo, including your own uncommitted work
CARTA_WEB_DIR=internal/server/web go run ./cmd/carta serve .   # viewer served from disk, reload to see edits
```

## Layout

- `internal/model` is the UI-independent contract (C4 model plus git activity). Change it deliberately:
  every renderer depends on it.
- `internal/scan` turns a directory into the model: `files.go` (listing), `manifest.go` (containers),
  `group.go` (components), `lang.go` (LOC and imports), `resolve.go` (relations and external systems),
  `known.go` (library → system, framework, and agent tables), `baseline.go` (architecture at past revisions).
- `internal/gitstat` reads history and the worktree as per-file line counts.
- `internal/export` renders the model as text (`summary.go`), LikeC4 (`likec4.go`), and computes activity
  and architecture diffs.
- `internal/server` serves the embedded viewer (`web/`) and `/api/model`, and builds the standalone HTML export.
- `cmd/carta` is the CLI.

## Conventions

- Standard library only, in Go and in the viewer (no npm, no bundler, no CDN). The binary must work offline.
- Keep the viewer a single `app.js` + `style.css`; colors are CSS variables with light and dark values.
- Detection tables (`known.go`) are data: extend them rather than adding special cases in code.
- Add a test next to the code you change; `internal/scan/scan_test.go` builds small polyglot git repositories.
- Carta is used only in desktop and laptop browsers. Phone and mobile layouts are outside the project scope.
- Check UI changes in both themes at desktop and laptop widths (`?theme=light` / `?theme=dark` force a theme).

<!--as:rules-->
Project rules: read and follow @.agents/rules.md before starting any task.
<!--/as:rules-->
