# Shared Notes

A minimal notes app with real-time collaborative editing. You register with
a username and an email, activate the account from the link emailed to you,
and then sign in with the username (the email stays private, for recovery).
Write notes, share them by username with **Can view** or **Can edit**
access, and edit the same note together.
Up to 10 people can edit one note at once, and their changes merge
conflict-free.

**Stack:**
* A Go monolith (net/http, pgx, WebSockets) on PostgreSQL.
* The Yjs CRDT in a no-build vanilla JS front end.
* A distroless Docker image, deployed on AWS ECS Fargate + RDS.

## Environments

| | Local (development) | Production |
|---|---|---|
| Start / deploy | `docker compose up --build` | GitHub **Actions → Deploy to production → Run workflow** |
| URL | http://localhost:8080 | `https://notes.<your domain>` (AWS Mumbai, `ap-south-1`) |
| Email | Mailpit, http://localhost:8025 | Amazon SES |
| Settings | `.env` (copy `.env.example`) | ECS task definition |

The two never share data. Production setup, deploys and rollbacks are in
[docs/DEPLOY_AWS.md](docs/DEPLOY_AWS.md) (Part 0 for the domain, Part 10c for
the deploy button).

## Run locally

```sh
cp .env.example .env      # once; edit ADMIN_EMAILS and LOG_LEVEL as you like
docker compose up --build
# app:  http://localhost:8080  (register with the ADMIN_EMAILS address, open the activation link in Mailpit, sign in: you're admin)
# mail: http://localhost:8025  (Mailpit inbox: activation, email-change and password reset emails land here)
# logs: docker compose logs -f app        (LOG_LEVEL=debug docker compose up for more detail)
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
./test/e2e/run.sh                                      # end-to-end: activation, 10 live editors, view/edit sharing, revocation, persistence
./test/ui/run.sh                                       # browser test in Chromium (Playwright, via Docker)
go run ./test/load -notes 20 -editors 10 -dur 30s      # load test (activates its users through Mailpit)
```

## Docs

* [docs/DESIGN.md](docs/DESIGN.md) covers the architecture, sync protocol,
  data model, security, capacity and decisions.
* [docs/DEPLOY_AWS.md](docs/DEPLOY_AWS.md) is the step-by-step AWS console
  setup for production, plus the one-button deploy.

## Layout

```
cmd/server        entrypoint (config, migrations, HTTP server)
internal/api      REST + WebSocket handlers, middleware, rate limiting
internal/collab   per-note collaboration hubs (ordering, fan-out, compaction)
internal/store    PostgreSQL access
internal/auth     accounts, activation and email verification, passwords, sessions, password reset
internal/notes    note rules: sharing (viewer/editor), roles, who may edit
internal/admin    user and note administration
internal/logging  slog setup and request-scoped log attributes
internal/rbac     user types (admin/std/premium) and their permissions
internal/mail     email Sender interface: SMTP (SES) and log implementations
migrations        embedded SQL migrations
web/static        UI: app.js (router), views/ (one module per screen), api.js, collab.js, log.js, vendored Yjs
test/e2e, test/ui, test/load
```
