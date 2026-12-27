# Tasks

## Reviewing recent work

- [x] Rank changed paths by lines touched, filter by path and highlight matching map elements.
- [x] Scope commit rows to the selection and open files directly from commit details.
- [x] Keep names and change counts readable on fitted laptop maps.
- [x] Handle quiet repositories, shorter history windows and directories without Git.
- [x] Reuse scanned line counts for untracked files and expire old activity on live refresh.
- [x] Update the developer guidance in `AGENTS.md` and the review workflow in the README.

## Review: accuracy, speed, and a more visual viewer

- [x] Scan files in parallel, run Git concurrently, and keep only the history caches in use.
- [x] Fix accented paths missing from activity, symlinked sources being counted, ambiguous `tsconfig`
  aliases resolving at random, and rebased commits dated by authorship instead of landing.
- [x] Map Svelte and Vue files, split very wide directories, and fold generic SQL clients into their engine.
- [x] Give the map most of the window, keep it in place while selecting, and show names when zoomed out.
- [x] Show dependency cycles and who added the lines.


## Podman and project switching

- [x] Build a reusable Podman image with the viewer and Git included.
- [x] Serve a mounted parent directory with `--projects` and choose its projects in the browser.
- [x] Keep project selection independent per browser tab and scope maps and Git comparisons to it.
- [x] Restrict selection to direct, non-hidden directories and reject traversal and linked folders.
- [x] Document a read-only mount, non-root execution, and loopback port publishing.
- [x] Verify Go, viewer, and Podman integration checks, including live host edits and Git history.
- [x] Check the project picker in light and dark themes at desktop and laptop widths.

Verified with `go test ./... -race`, `go build ./...`, `go vet ./...`, all 25 viewer tests,
and the built image's `node scripts/podman-smoke.cjs` integration test. Chrome visual checks cover
light and dark themes at 1366 × 900 and 1920 × 1080, plus switching between two local repositories
without restarting the container.

## Git version comparison

- [x] Choose any two local commits, tags, or branches in the live frontend.
- [x] Reconstruct each version's architecture without checking out or changing the analyzed project.
- [x] Compare containers, components, dependencies, files, lines of code, and test lines of code.
- [x] Show added and removed architecture elements and changed files, with maps for both versions.
- [x] Keep selected comparisons stable while the live project refreshes every 30 seconds.
- [x] Verify scanner, API, and frontend behavior; check light/dark themes and phone width.

Comparisons use Git data already available locally. Test lines of code describe the amount of test
code; they are not execution coverage.

Verified with `go test ./... -race`, `go build ./...`, `go vet ./...`, and all 14 viewer tests
(`node --test internal/server/web_test.cjs`). Chrome checks cover light and dark themes,
a 390 × 844 phone viewport, invalid revisions, and returning to the live view.
