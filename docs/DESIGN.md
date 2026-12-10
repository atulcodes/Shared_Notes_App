# Shared Notes — Design Document

> **Living document.** Every change to architecture, API, sync protocol, data
> model, configuration, limits or deployment must update this file in the same
> commit and add a line to the [Changelog](#13-changelog). (Rule enforced via `CLAUDE.md`.)

| | |
|---|---|
| Status | v1 implemented |
| Last updated | 2026-12-10 |
| Repo | https://github.com/atulcodes/Shared_Notes_App |

---

## 1. Goals and requirements

| # | Requirement | How it is met |
|---|---|---|
| R1 | Users can register and sign in | Email + password (bcrypt), server-side sessions in an HttpOnly cookie (§6) |
| R2 | Users can create notes | `POST /api/notes`; a note is a collaborative document (title + body) |
| R3 | Share a note with another user | Owner invites by email; invitee gets the `editor` role (§7) |
| R4 | Anyone with access can modify the note | Owner and editors edit the same live document |
| R5 | Up to 10 users editing one note simultaneously | Real-time sync over WebSocket with a CRDT (Yjs), so concurrent edits merge without conflicts. Hard cap of 10 distinct users per note (configurable) (§5) |
| R6 | Withstand 1K DAU | One small instance handles ~1,000 writes/s at p99 112 ms (load test, §8), far above 1K DAU |
| R7 | Crisp, uncluttered UI | Two-pane layout (note list + editor), no toolbars or formatting chrome, light/dark, mobile-friendly |
| R8 | Monolith, containerised, deployable to AWS | One Go binary serves the API, the WebSocket and the embedded web UI; a 13 MB distroless image; ECS Fargate + RDS (§9) |

**Non-goals (v1):** rich text formatting, read-only sharing, public links,
email verification and password reset, note history UI, multi-region.

## 2. Architecture

```mermaid
flowchart LR
  subgraph Browser
    UI[app.js<br/>list, auth, share UI]
    CS[collab.js<br/>Yjs doc + sync]
  end
  subgraph Monolith["Go monolith (one container)"]
    HTTP[REST API<br/>net/http]
    WS[WebSocket endpoint]
    HUB[Collab manager<br/>one hub per open note]
    STATIC[Embedded static files]
  end
  PG[(PostgreSQL)]
  UI -- JSON/HTTPS --> HTTP
  CS -- binary frames/WSS --> WS
  WS --> HUB
  HTTP --> PG
  HUB --> PG
  STATIC -. served to .-> Browser
```

* **Monolith.** `cmd/server` is the only deployable. Packages:
  * `internal/api`: routes, middleware, auth handlers, the WebSocket handler
  * `internal/collab`: hubs
  * `internal/store`: Postgres
  * `internal/auth`: passwords and sessions
  * `web`: the embedded UI
  * `migrations`: the embedded SQL
* **No build step for the front end.** It is vanilla ES modules. Yjs is
  vendored as a single ESM file (`web/static/vendor/yjs.mjs`), so there is no
  CDN dependency at runtime.
* **Stateless HTTP, stateful WebSockets.** REST requests can be served by any
  instance, but live collaboration keeps per-note state in process memory.
  That is why exactly one instance serves at a time (§8.2).

## 3. Tech stack and rationale

| Layer | Choice | Why |
|---|---|---|
| Language | Go 1.27 | Goroutines suit long-lived WebSockets; a single static binary; low memory |
| HTTP | stdlib `net/http` (1.22+ pattern routing) | No framework needed; fewer dependencies |
| WebSocket | `github.com/coder/websocket` | Context-aware, maintained, built-in Origin checks |
| DB | PostgreSQL 17 + `pgx/v5` pool | Relational data (users, ACLs), transactional compaction; RDS-managed on AWS |
| Conflict resolution | **Yjs CRDT** (client side) | Proven merge semantics for concurrent text edits and offline edits. The server stays simple: it never parses Yjs |
| Passwords | bcrypt (cost 10) | Standard; constant-time-ish failure path with a dummy hash |
| Front end | Vanilla JS modules + CSS | Crisp, fast, nothing to build |
| Container | Multi-stage build → distroless `static:nonroot` | ~13 MB, no shell, non-root |
| Cloud | AWS ECS Fargate, ALB, RDS, ECR, Secrets Manager | Managed, no servers to patch; the ALB supports WebSockets natively |
| CI/CD | GitHub Actions (OIDC → IAM role) | Tests on every push; build → ECR → ECS on `main`, with no long-lived AWS keys |

**Alternatives considered.**
* *Operational transform (OT) on the server:* rejected because it needs
  server-side transformation logic and is hard to get right.
* *Last-write-wins on whole-note saves:* rejected because it loses
  concurrent edits, which fails R5.
* *Redis pub/sub for fan-out:* unnecessary at this scale (§8.3).

## 4. Data model

```
users(id, email CITEXT UNIQUE, name, password_hash, created_at)
sessions(token_hash PK, user_id → users, expires_at)
notes(id UUID, owner_id → users, title, content, ydoc BYTEA, snapshot_seq, created_at, updated_at)
note_access(note_id → notes, user_id → users, role ∈ {owner, editor}, PK(note_id,user_id))
note_updates(seq BIGSERIAL PK, note_id → notes, data BYTEA, created_at)
```

* `notes.ydoc` is the compacted Yjs state. `note_updates` holds the updates
  received since the last compaction (`seq > snapshot_seq`).
* `notes.title` and `notes.content` are a **plain-text projection** written
  at compaction time. They exist only to render and search the note list
  without decoding Yjs on the server.
* Deleting a note cascades to its access rows and updates. Deleting a user
  cascades to their sessions, notes and access rows.
* Migrations are embedded SQL files applied at startup, guarded by an
  advisory lock (`schema_migrations` table).

## 5. Real-time collaboration

### 5.1 Protocol (`GET /api/notes/{id}/ws`)

Binary frames carry `[type:1][seq:8, big-endian][payload]`:

| Dir | Type | Meaning |
|---|---|---|
| S→C | 1 `snapshot` | Compacted state; `seq` = last update folded into it |
| S→C | 2 `update` | Another user's update, with its sequence number |
| C→S | 2 `update` | A local update (the `seq` field is absent: `[2][payload]`) |
| S→C | 3 `ack` | Your update was stored durably as `seq` |

Text frames carry JSON:
* `{"type":"synced","seq"}` marks the end of the initial state.
* `{"type":"presence","users":[{id,name}]}` lists who is connected.
* The client sends `{"type":"snapshot","seq","title","content","state"}`
  (base64 Yjs state) to compact the history.

Close codes: `4003` means access was revoked or the note was deleted; `4009`
means the note is full. The client does not auto-reconnect after either.

### 5.2 Server: the hub

There is one `Hub` per note that has at least one connection. Its mutex
serialises all work for that note:

1. **Join.** Check access (HTTP layer) and limits: at most 10 distinct users
   and 3 tabs per user. Load the snapshot and pending updates from the DB
   on first join. Capture the initial frames (snapshot, updates, `synced`)
   *before* the client is visible to broadcasts. Then broadcast presence.
2. **Update.** `INSERT` into `note_updates` (which assigns `seq`), append it
   to memory, ack the sender, and enqueue it to everyone else. Because the
   DB write and the fan-out happen under the same lock, **every client
   receives sequence numbers in increasing order**. If the DB write fails,
   nothing is broadcast and the socket closes, so the client resyncs.
3. **Snapshot.** Accept it only if `snapshot_seq ≤ seq ≤ lastSeq`. In one
   transaction, replace `ydoc`/`title`/`content` and delete the updates with
   `seq ≤ snapshot seq`.
4. **Leave.** Remove the client. The last one out discards the hub.

Each client has a 256-frame outbound buffer. A client that falls behind is
disconnected, never waited on, so one slow phone cannot stall nine other
editors.

### 5.3 Client: `collab.js`

* Local edits are batched every 60 ms (`Y.mergeUpdates`) into one frame.
* `seenSeq` is the highest sequence number the client has received, whether
  as an update or an ack. Since frames arrive in order, the local document
  contains **every** update with `seq ≤ seenSeq`.
* After 2.5 s with no edits (and nothing in flight), a client that made local
  edits sends a snapshot covering `seenSeq`.
* **Reconnect and offline.** Edits made while disconnected stay in the Yjs
  document. On reconnect, the client mirrors the server's initial state
  into a scratch document. At `synced` it sends
  `encodeStateAsUpdate(doc, stateVector(serverMirror))`, which is exactly
  what the server is missing. Backoff is 0.5 s doubling to 10 s, with jitter.
* Textarea binding: diffs the common prefix and suffix into Y.Text
  operations, and maps the caret through remote deltas. Ctrl/⌘-Z uses
  `Y.UndoManager`, so you undo only your own edits.

### 5.4 Why compaction is safe

A snapshot covering `S` is produced by a client whose document contains every
update with `seq ≤ S` (§5.3). So deleting those rows loses nothing. If the
document also contains updates with `seq > S`, those stay in
`note_updates` and get replayed over the snapshot on the next load. Yjs
updates are idempotent, so replaying them is harmless. A stale snapshot
(`S < snapshot_seq`) is ignored. A snapshot claiming a sequence number the
server has not issued (`S > lastSeq`) is rejected. This argument assumes a
**single serving instance** (§8.2).

## 6. Authentication and security

* **Sessions.** A 32-byte random token goes in the cookie `notes_session`,
  and only its SHA-256 is stored, so a DB leak does not leak sessions. The
  cookie is HttpOnly and `SameSite=Lax`, with `Secure` in production. The
  TTL is 14 days. Expired rows are purged hourly. Logout deletes the row.
* **Passwords.** bcrypt, 8–72 characters. Unknown emails are compared
  against a dummy hash so timing doesn't reveal which accounts exist.
* **Rate limiting.** Login and register allow 10 attempts per minute per IP
  (in memory, `AUTH_RATE_PER_MIN`). Behind the ALB the client IP comes from
  the last `X-Forwarded-For` hop (`TRUST_PROXY=true`).
* **CSRF.** `SameSite=Lax` cookies, and state-changing requests must be
  `application/json` (cross-site forms can't send that without a preflight,
  which is never granted). The WebSocket handshake checks `Origin` against
  `Host` (plus `ALLOWED_ORIGINS`).
* **Authorization.** Every note endpoint and the WebSocket check
  `note_access`. Notes you can't access return **404**, not 403, so their
  existence isn't leaked. Only the owner can share, remove others or delete.
  An editor can leave.
* **Revocation is immediate.** Removing a collaborator or deleting a note
  kicks the affected sockets (close `4003`).
* **Headers.** A strict CSP (`default-src 'self'`, no inline script or
  style), `X-Frame-Options: DENY`, `nosniff` and `Referrer-Policy`.
* **Input limits.** JSON bodies are capped at 64 KiB, WebSocket messages at
  4 MiB, titles at 200 characters and the content projection at 1 MiB.
* **Known gap.** The server cannot validate Yjs payloads, so a malicious
  *authorized* editor could corrupt a note they have access to. This is
  accepted in v1 because editors are trusted by the owner. Note history
  (§11) would be the remedy.

## 7. HTTP API

| Method & path | Who | Purpose |
|---|---|---|
| `POST /api/auth/register` `{email,name,password}` | public | Create an account and sign in |
| `POST /api/auth/login` `{email,password}` | public | Sign in |
| `POST /api/auth/logout` | any | End the session |
| `GET /api/me` | user | Current user |
| `GET /api/notes` | user | Notes I own or that are shared with me (title, preview, role) |
| `POST /api/notes` | user | Create a note → `{id}` |
| `GET /api/notes/{id}` | owner/editor | Metadata and my role |
| `DELETE /api/notes/{id}` | owner | Delete the note for everyone |
| `GET /api/notes/{id}/collaborators` | owner/editor | List the people with access |
| `POST /api/notes/{id}/collaborators` `{email}` | owner | Share with a registered user |
| `DELETE /api/notes/{id}/collaborators/{userId}` | owner, or self | Remove someone, or leave |
| `GET /api/notes/{id}/ws` | owner/editor | Live editing (§5) |
| `GET /healthz` | public | Liveness plus a DB ping (used by the ALB) |

Errors use the shape `{"error":"human readable message"}`.

## 8. Capacity, performance and scaling

### 8.1 Sizing for 1K DAU

Assume 1,000 daily users, with about 10% online at peak (≈100 concurrent
sockets), each typing at most a few batched updates per second. That works
out to under 200 writes/s at peak and typically far less.

**Load test** (`go run ./test/load`):
* Setup: 200 editors across 20 notes (10 per note), each sending an update
  every 200 ms for 30 s. The app container was capped at **0.5 vCPU / 1 GB**,
  the same size as the Fargate task.

| updates/s | frames fanned out | errors | ack p50 | p95 | p99 | max | memory |
|---|---|---|---|---|---|---|---|
| 993 | 299,300 | 0 | 24 ms | 98 ms | 112 ms | 282 ms | ~60 MB |

That is about 5× the projected peak write rate, at 2× the projected
concurrency. The bottleneck is a single-row `INSERT` per update. Postgres on
`db.t4g.micro` handles this comfortably. Compaction keeps `note_updates`
small.

### 8.2 Single serving instance (by design)

Hubs live in process memory. If two instances served the same note:
* Their clients would not see each other's edits live.
* Worse, interleaved sequence numbers would break the compaction argument
  in §5.4.

This is enforced in code. At startup each instance blocks on a Postgres
advisory lock (`AcquireSingleton`) and only starts serving once it holds it.
If the lock's connection drops (for example during a DB failover), the
process exits and ECS restarts it. ECS is configured with **min 0% / max
100%** so a deploy stops the old task before starting the new one.

During a deploy or a crash, editors see "Reconnecting…" for roughly 30–90 s.
Their edits are kept locally and merged automatically on reconnect (§5.3).
That is acceptable for the target scale, but it is the main trade-off of v1.

### 8.3 Scaling path (when needed)

1. **Vertical.** A larger Fargate task (1–4 vCPU) and RDS class. This covers
   roughly 10–50K DAU.
2. **Horizontal, partitioned by note.** Run N instances and route each note's
   WebSocket to an owner instance. The REST API is already stateless. Two
   ways to do it:
   * Consistent hashing on the note ID at a proxy, with per-note leases in
     Postgres in place of the global lock.
   * Making the sequence assignment and fan-out global with Postgres
     `LISTEN/NOTIFY` or Redis Streams, plus per-instance in-order delivery.
3. Move the rate limiter to Redis once there is more than one instance.

## 9. Deployment

* **Local:** `docker compose up --build` starts Postgres and the app on
  `:8080`.
* **AWS** (step by step in [DEPLOY_AWS.md](DEPLOY_AWS.md)):

```mermaid
flowchart LR
  U[Users] -->|HTTPS/WSS| ALB[Application Load Balancer<br/>ACM certificate]
  ALB -->|HTTP :8080| ECS[ECS Fargate service<br/>1 task · 0.5 vCPU · 1 GB]
  ECS -->|TLS :5432| RDS[(RDS PostgreSQL 17<br/>db.t4g.micro)]
  ECS -. pulls image .-> ECR[ECR]
  ECS -. DB credentials .-> SM[Secrets Manager<br/>RDS-managed secret]
  ECS -. logs .-> CW[CloudWatch Logs]
  GH[GitHub Actions] -->|OIDC role: push image, redeploy| ECR
```

**Security groups.** Internet → ALB on 80/443 only. ALB → app on 8080 only.
App → DB on 5432 only. RDS is not publicly accessible.

**Configuration (environment variables):**

| Variable | Default | Notes |
|---|---|---|
| `ADDR` | `:8080` | Listen address |
| `DATABASE_URL` | local dev URL | Or set `DB_HOST`, `DB_PORT`, `DB_NAME`, `DB_USER`, `DB_PASSWORD`, `DB_SSLMODE` (default `require`). This is how ECS injects the RDS secret |
| `DB_MAX_CONNS` | 20 | pgx pool size (one more connection is held for the instance lock) |
| `SECURE_COOKIES` | `false` | Set to `true` behind HTTPS |
| `TRUST_PROXY` | `false` | Set to `true` behind the ALB (client IP from `X-Forwarded-For`) |
| `SESSION_TTL_HOURS` | 336 | 14 days |
| `MAX_EDITORS_PER_NOTE` | 10 | Distinct users connected to one note at once |
| `AUTH_RATE_PER_MIN` | 10 | Login/register attempts per IP per minute |
| `ALLOWED_ORIGINS` | none | Extra WebSocket origins (comma-separated host patterns) |

## 10. Testing

| Layer | What | How |
|---|---|---|
| Unit | Hub ordering, the 10-user cap, compaction rules, kick, failed-write handling, 10 goroutines × 50 concurrent updates in identical order | `go test -race ./...` |
| End-to-end | Runs the **real browser sync code** (`collab.js` + Yjs) in Node against the running stack. Covers register, login, sharing and authorization; 10 live editors with the 11th refused; 400 concurrent inserts with none lost; concurrent inserts and deletes converging; revoking a live editor; persistence and compaction; delete | `./test/e2e/run.sh` |
| Load | §8.1 | `go run ./test/load` |
| CI | Unit and e2e on every push and PR | `.github/workflows/ci.yml` |

## 11. Known limitations and future work

* Plain text only. Rich text would be possible with `Y.XmlFragment` and an
  editor such as ProseMirror or Tiptap, but that needs a JS build step.
* No password reset or email verification. Sharing requires the invitee to
  have registered already.
* There is no version history UI. The update log is compacted away, so
  history would need periodic snapshot retention.
* Rolling deploys cause a short reconnect window (§8.2).
* The note list is capped at 500 entries, with client-side search only.
  Server-side full-text search (Postgres `tsvector`) would come next.
* There are no live cursors of other users yet. Presence only shows avatars.

## 12. Decision log

| Date | Decision | Reason |
|---|---|---|
| 2026-12-10 | CRDT (Yjs) on the client; the server is a relay plus durable ordered log | Correct concurrent edits for 10 users with a simple server |
| 2026-12-10 | PostgreSQL over SQLite | Managed (RDS), backups, room to grow; the user's choice |
| 2026-12-10 | Monolith with an embedded UI, containerised | User requirement; one artifact to deploy |
| 2026-12-10 | Opaque DB-backed session tokens over JWTs | Instant revocation and logout; no key management |
| 2026-12-10 | Single serving instance enforced by an advisory lock | Correctness of in-memory hubs; capacity is ample for 1K DAU |
| 2026-12-10 | AWS: ECS Fargate + ALB + RDS, set up via a console runbook, with GitHub OIDC for CD | User wants AWS and console steps; no servers to manage; no static keys |

## 13. Changelog

* **2026-12-10.** v1:
  * Auth, notes, sharing.
  * Real-time collaboration (Yjs over WebSocket) with a 10-editor cap.
  * Docker image and compose.
  * CI and the AWS deploy workflow.
  * The AWS console runbook.
