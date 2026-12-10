# Shared Notes

A minimal notes app with real-time collaborative editing. You can register,
write notes, share them with other users, and edit the same note together.
Up to 10 people can edit one note at once, and their changes merge
conflict-free.

**Stack:**
* A Go monolith (net/http, pgx, WebSockets) on PostgreSQL.
* The Yjs CRDT in a no-build vanilla JS front end.
* A distroless Docker image, deployed on AWS ECS Fargate + RDS.

## Run locally

```sh
ADMIN_EMAILS=you@example.com docker compose up --build
# open http://localhost:8080 and register as you@example.com to get the Admin panel
```

Without Docker for the app (Postgres still required):

```sh
docker compose up -d db
go run ./cmd/server
```

## Test

```sh
go test -race ./...                                    # unit tests
AUTH_RATE_PER_MIN=1000 ADMIN_EMAILS=admin-e2e@example.com docker compose up -d --build   # start the stack
./test/e2e/run.sh                                      # end-to-end: 10 live editors, sharing, revocation, persistence
go run ./test/load -notes 20 -editors 10 -dur 30s      # load test
```

## Docs

* [docs/DESIGN.md](docs/DESIGN.md) covers the architecture, sync protocol,
  data model, security, capacity and decisions.
* [docs/DEPLOY_AWS.md](docs/DEPLOY_AWS.md) is the step-by-step AWS console
  setup, plus GitHub Actions CD.

## Layout

```
cmd/server        entrypoint (config, migrations, HTTP server)
internal/api      REST + WebSocket handlers, middleware, rate limiting
internal/collab   per-note collaboration hubs (ordering, fan-out, compaction)
internal/store    PostgreSQL access
internal/auth     passwords, sessions
internal/rbac     user types (admin/std/premium) and their permissions
migrations        embedded SQL migrations
web/static        UI (app.js, collab.js, styles.css, vendored Yjs)
test/e2e, test/load
```
