# CLAUDE.md

Shared Notes: a Go monolith with a collaborative notes UI. See README.md for
commands and docs/DESIGN.md for the architecture.

## Standing rule: keep the design document current

`docs/DESIGN.md` is a **living design document**. Whenever you change anything
it describes, update it **in the same change**. That includes:
* architecture
* the HTTP API
* the WebSocket/sync protocol
* the data model or migrations
* security behaviour
* configuration or environment variables
* limits
* capacity numbers
* deployment or CI/CD

How to update it:
- Edit the affected sections so they describe the code as it now is.
- Add a dated entry to **§13 Changelog**, and to **§12 Decision log** for any
  non-obvious choice (with the reason).
- Bump "Last updated" in the header table.
- If the AWS setup changes (new env var, port, resource or IAM permission),
  also update `docs/DEPLOY_AWS.md`.
- Don't finish a task that touched these areas without having done this.

## Conventions

- Go: stdlib first. Run `gofmt`, `go vet ./...` and `go test -race ./...`
  before committing.
- Front end: vanilla ES modules with no build step. The CSP forbids inline
  scripts and styles, so never use `style=` attributes or inline handlers.
- Schema changes: add a new numbered file in `migrations/`. Never edit an
  applied one.
- The server treats Yjs data as opaque bytes. Keep the ordering and
  compaction guarantees in `internal/collab/hub.go` (DESIGN.md §5.4).
- One serving instance at a time is a deliberate invariant (DESIGN.md §8.2).
  Don't scale the ECS service above 1 without redesigning it.
- End-to-end check after collaboration changes: `./test/e2e/run.sh`,
  against `AUTH_RATE_PER_MIN=1000 docker compose up -d --build`.
