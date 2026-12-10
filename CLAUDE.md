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

## Standing rule: always write code following SOLID principles

Apply SOLID to every change, in Go and in JS:

- **Single responsibility.** Each package, file, type and function has one
  reason to change.
  * HTTP handlers stay thin: decode, validate, call a service, write the
    response.
  * Business rules live in services (for example `auth.PasswordResetter`),
    and SQL lives in `internal/store`.
  * Split a file once it mixes concerns (as `api/account.go` and
    `api/admin.go` do).
- **Open/closed.** Extend behaviour by adding code, not by editing what
  works:
  * new permissions go in the `rbac` grants table;
  * new mail transports implement `mail.Sender`;
  * new auth screens add an entry to `AUTH_MODES`.
- **Liskov substitution.** Every implementation of an interface must honour
  the same contract, including errors and edge cases (for example,
  `LogSender` and `SMTPSender` both return nil only when the message was
  handled). Fakes in tests behave like the real thing.
- **Interface segregation.** Define small interfaces **where they are
  consumed**, listing only the methods that consumer uses (for example
  `auth.ResetStore` or `collab.Store`). Don't create one big
  `Store`-shaped interface.
- **Dependency inversion.** Depend on those interfaces and inject concrete
  implementations from `cmd/server/main.go`. Don't construct dependencies
  inside the code that uses them (no global clients or `time.Now()` in
  logic; inject a clock where it matters). This keeps logic unit-testable
  with fakes.

Stay pragmatic: no interface for a single concrete type that tests never
need to replace, and no layers that add nothing. When you touch older code
that breaks these principles, improve it if it's in scope, or note it.

## Commits

- Make small, meaningful commits: one logical change each, and each one
  should build (`go build ./... && go vet ./...`).
- Use Conventional Commits:
  * `feat(scope):`, `fix(scope):`, `refactor:`, `test:`, `docs:`,
    `build:`, `ci:`, `chore:`
  * Write a short imperative subject.
  * Add a body explaining *why* when it isn't obvious.
- Include the matching `docs/DESIGN.md` update in the same commit as the
  change it describes.
- Push over SSH (`origin` = `git@github.com:atulcodes/Shared_Notes_App.git`).
  The GitHub repo uses **SHA-256** object format, so any fresh clone or
  re-init must use it too (`git init --object-format=sha256`).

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
- Authorization: gate features on **permissions** (`internal/rbac`,
  `u.Can(...)`, `requirePermission(...)`, and `can(...)` in `app.js`), never
  on user-type names. Add new permissions to the grants table (DESIGN.md
  §6.1).
- Email goes through `mail.Sender`. Locally, docker-compose runs Mailpit
  (inbox at http://localhost:8025). Never log or store raw reset or session
  tokens: store only their SHA-256.
- Users sign in with a username. Email is private: show it only to the
  user themselves and to admins.
- End-to-end check after collaboration, permission or account changes:
  `./test/e2e/run.sh`, against
  `AUTH_RATE_PER_MIN=1000 ADMIN_EMAILS=admin-e2e@example.com docker compose up -d --build`.
