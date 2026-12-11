# Shared Notes — Design Document

> **Living document.** Every change to architecture, API, sync protocol, data
> model, configuration, limits or deployment must update this file in the same
> commit and add a line to the [Changelog](#13-changelog). (Rule enforced via `CLAUDE.md`.)

| | |
|---|---|
| Status | v1 implemented |
| Last updated | 2026-12-11 (home page from the logo; sign-out goes home) |
| Repo | https://github.com/atulcodes/Shared_Notes_App |

---

## 1. Goals and requirements

| # | Requirement | How it is met |
|---|---|---|
| R1 | Users can register and sign in | Registration takes a **username and an email** (both required). The account is **activated by a link sent to that email**; only then can it sign in, with **username** + password (bcrypt) and a server-side session in an HttpOnly cookie. Email is private and used only for activation and recovery (§6, §6.3) |
| R2 | Users can create notes | `POST /api/notes`; a note is a collaborative document (title + body) |
| R3 | Share a note with another user | Owner shares **by username only** (never email), choosing **Can view** (`viewer`) or **Can edit** (`editor`, which includes viewing), and can change it later (§6, §7) |
| R4 | People with edit access can modify the note | Owner and editors edit the same live document; viewers watch it update live but can't change it, enforced by the server (§5.2) |
| R5 | Up to 10 users editing one note simultaneously | Real-time sync over WebSocket with a CRDT (Yjs), so concurrent edits merge without conflicts. Hard cap of 10 distinct users per note (configurable) (§5) |
| R6 | Withstand 1K DAU | One small instance handles ~1,000 writes/s at p99 112 ms (load test, §8), far above 1K DAU |
| R7 | Crisp, uncluttered UI | Two-pane layout (note list + editor), no toolbars or formatting chrome, mobile-friendly. Warm "paper and ink" palette with a terracotta accent, in light and dark (follows the OS, or the user's choice from the theme button), all text at WCAG AA contrast |
| R8 | Monolith, containerised, deployable to AWS | One Go binary serves the API, the WebSocket and the embedded web UI; a 13 MB distroless image; ECS Fargate + RDS (§9) |
| R9 | An admin with every permission | `admin` user type: open, edit, share or delete any note, manage users; an admin panel in the UI (§6.1) |
| R10 | Room for role-based features (e.g. premium) | Every user has a `user_type` (`admin`/`std`/`premium`), and code checks **permissions** granted per type (§6.1) |
| R11 | Forgot password | Emailed single-use reset link to the account's registered (verified) email, 30-minute expiry; the email also reminds the user of their username (§6.2) |
| R12 | Nobody can claim someone else's email | Emails are verified by an emailed link. Only a verified email is unique, activates an account, receives reset links or grants admin (§6.3) |
| R13 | Proper logging | Structured, levelled logs (`log/slog`) with a request ID on every line, an access log, and no secrets or emails logged (§9.1) |
| R14 | Normalised schema, nothing stored that isn't needed | Each fact has one home: ownership only in `notes.owner_id`, a 200-character preview instead of the note's full text, no copy of the username as the display name (§4) |

**Non-goals (v1):** rich text formatting, public links, note history UI,
multi-region.

## 2. Architecture

```mermaid
flowchart LR
  subgraph Browser
    UI[app.js + views/<br/>list, auth, share, admin UI]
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

* **Monolith.** `cmd/server` is the only deployable. Its `main.go` is the
  composition root: it builds every concrete dependency and injects it.
  Packages, by layer:
  * **HTTP** (`internal/api`): thin handlers that decode, validate shape,
    call a service and write the response. `server.go` declares the small
    interfaces each handler group consumes (`Accounts`, `Sessions`,
    `PasswordResets`, `EmailVerification`, `Notes`, `Admin`, `Live`) and
    the routes; `middleware.go` holds the request ID, access log, security
    headers, CSRF, auth and rate limiting; `respond.go` maps errors to
    status codes (and logs 5xx).
  * **Services** (business rules, no SQL, no HTTP):
    * `internal/auth`: `Accounts` (register, authenticate, check
      credentials, validate email changes), `EmailVerifier` (activation and
      email-change links), `Sessions`, `PasswordResetter`, validation,
      password hashing
    * `internal/notes`: create, list, open, delete, share (as viewer or
      editor), change roles and unshare, including who may manage or edit a
      note and updating or kicking live connections
    * `internal/admin`: user and note administration, with the lockout
      guards
    * `internal/collab`: hubs (live editing)
    * `internal/rbac`: user types and permissions
  * **Infrastructure:**
    * `internal/store`: Postgres, one file per area (`users.go`,
      `sessions.go`, `notes.go`, `documents.go`, `admin.go`,
      `password_reset.go`, `email_verification.go`, `singleton.go`)
    * `internal/mail`: the `Sender` interface, with SMTP and log
      implementations
    * `internal/audit`: the audit log (`audit.Logger.Record`)
    * `internal/logging`: builds the `slog` logger from config and carries
      request-scoped attributes in the context (§9.1)
    * `internal/config`: environment parsing
  * **Shared:** `internal/apperr`, typed errors (`Invalid`, `Unauthorized`,
    `Forbidden`, `NotFound`, `Conflict`, `TooManyRequests`), optionally with
    a machine-readable `Code` (for example `not_activated`). Services return them and
    `api/respond.go` turns the kind into an HTTP status, so services never
    know about HTTP.
  * `web`: the embedded UI; `migrations`: the embedded SQL.
* **Each service declares the interfaces it needs** (for example
  `notes.Store`, `admin.Live`, `auth.ResetStore`) with only the methods it
  calls. `*store.Store` and `*collab.Manager` satisfy them implicitly, and
  unit tests substitute fakes. Services take an optional `Log *slog.Logger`
  (nil discards), injected by `main.go`.
* **Front end modules** (`web/static`):
  * `app.js`: the entry point and router
  * **Home page (`#/home`, and `#/` when signed out):** `views/landing.js` shows
    `tpl-landing`, a static page that presents the app: a hero with an
    HTML/CSS mock-up of a shared note (live cursors, presence, "Saved"),
    eight feature cards, three "how it works" steps and a closing call to
    action, all linking to `#/register` or `#/login`. It uses the palette
    variables, so it follows light and dark, and it stacks to one column on
    phones (feature cards put the icon beside the text there). The typing
    animation stops under `prefers-reduced-motion`. Every other signed-out
    route still opens the sign-in screen, whose heading is "Sign in" (no
    "Welcome back" for first-time visitors) and whose logo links home.
    Signed in, the sidebar logo opens `#/home` (`#/` opens the notes). The
    page then shows "Signed in as …", **Open my notes** and **Sign out**
    instead of the sign-in and sign-up links: items carry `only-in` or
    `only-out`, and the page's `signed-in` class picks which show.
    Choosing **Sign out** goes to the home page; an expired session (a
    401) still goes to the sign-in screen.
  * **Landing (`#/`, signed in):** there is no empty "select a note" screen. Signing
    in, or any visit to `#/` (Back from admin, after deleting a note),
    opens the most recently edited note in the user's list, their own or
    shared with them (`shell.js` `openLatestNote`). With no notes, it
    creates one empty note and opens it, ready to type in. Visiting again
    reuses that note, since it is now the latest. The redirect replaces
    `#/` in the history (`navigate(…, { replace: true })`), so Back
    doesn't bounce. On small screens the editor's "←" just shows the list
    over the open note; tapping that note again shows it
  * `log.js`: levelled browser logging (§9.1)
  * `api.js`: every endpoint call; errors carry the status, `code` and
    the server's request ID
  * `dom.js`: rendering helpers. `render()` also gives every password
    input a Show/Hide toggle (`password-reveal.js`), so new password
    fields get it without extra code. It also replaces every
    `[data-ref=themeSlot]` with the theme button
    (`views/theme-switch.js`)
  * **No layout shift:** messages never move what the user is looking
    at. Error lines are `.slot`s that keep their space when empty; the
    username status has a fixed height (one line of text, one
    non-wrapping row of suggestion chips, showing only whole chips); on
    the sign-in screens errors sit below the button; the auth card and
    dialogs are top-anchored so they only grow downwards; the editor
    banner floats over the bottom edge. The UI test checks this
  * **Created and last edited** (`time.js`, `views/note-times.js`): the
    editor shows "Created … · Edited … by …" under the access line, both
    on fixed, non-wrapping lines; the sidebar shows "5 min ago by Bob".
    Times are friendly and local ("just now", "today at 2:05 pm",
    "yesterday at …", a weekday, then a date; clock times are always
    12-hour with a lowercase am/pm whatever the browser's locale, while
    dates follow it), exact on hover ("10 Dec
    2026 at 2:05 pm"), and
    refreshed every 30 s (editor) / 60 s (list). The editor is named on
    shared notes ("you" for your own edits); on a private note it is
    always you, so it is left out. Someone else's edit is always named.
    Live edits update it as they happen (`NoteSession` `onEdited`, from
    the `edited` frame); the backlog sent on (re)connecting doesn't count
  * **Resizable sidebar** (`views/sidebar-resize.js`): drag its right
    edge (200–520 px, never more than half the window), or focus the
    handle (`role="separator"`) and use ←/→ (Shift for bigger steps),
    Home/End; double-click resets to 280 px. The width is kept in
    `localStorage` (`sidebarWidth`, absent = default) and applied as the
    `--sidebar-w` custom property. Hidden on small screens, where the
    sidebar is full width
  * **Theme:** `theme-boot.js` (a classic script in `<head>`) applies the
    saved choice before the first paint; `theme.js` stores it in
    `localStorage` (`theme` = `light` or `dark`; absent = follow the OS)
    and keeps other tabs in step. Colours are `light-dark()` pairs in
    `styles.css`, driven by `color-scheme`, which `[data-theme]` pins
  * `state.js`: client state and `can(...)`
  * `router.js`: navigation
  * `live.js`: owns the open note session
  * `collab.js`: Yjs sync
  * `views/`: one module per screen (`landing`, `auth`, `shell`, `list`,
    `editor`, `share`, `admin`, `email`, `session`, `save-status`). Auth screens and admin tabs are data
    tables (`AUTH_MODES`, `TABS`), so new ones are added as entries.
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
| Email | stdlib `net/smtp` → Amazon SES (SMTP interface); Mailpit locally | No SDK dependency; any SMTP provider works; Mailpit catches local mail and has an API the e2e test reads |
| Front end | Vanilla JS modules + CSS | Crisp, fast, nothing to build |
| Container | Multi-stage build → distroless `static:nonroot` | ~13 MB, no shell, non-root |
| Cloud | AWS ECS Fargate, ALB, RDS, ECR, Secrets Manager | Managed, no servers to patch; the ALB supports WebSockets natively |
| CI/CD | GitHub Actions (OIDC → IAM role) | Tests on every push; production deploys by a **Deploy to production** button (manual `workflow_dispatch`), with no long-lived AWS keys |

**Alternatives considered.**
* *Operational transform (OT) on the server:* rejected because it needs
  server-side transformation logic and is hard to get right.
* *Last-write-wins on whole-note saves:* rejected because it loses
  concurrent edits, which fails R5.
* *Redis pub/sub for fan-out:* unnecessary at this scale (§8.3).

## 4. Data model

```
users(id, username CITEXT UNIQUE, email CITEXT, email_verified_at, name NULL, password_hash,
      user_type ∈ {admin, std, premium} DEFAULT std, created_at)
  -- UNIQUE(email) WHERE email_verified_at IS NOT NULL; name NULL = show the username
email_verifications(token_hash PK, user_id → users, email, expires_at, created_at)
password_resets(token_hash PK, user_id → users, expires_at, created_at)
sessions(token_hash PK, user_id → users, expires_at, created_at)
notes(id UUID, owner_id → users, title, preview ≤ 200 chars, ydoc BYTEA, snapshot_seq, created_at, updated_at,
      updated_by → users NULL)
note_access(note_id → notes, user_id → users, role ∈ {editor, viewer}, created_at, PK(note_id,user_id))
note_updates(seq BIGSERIAL PK, note_id → notes, data BYTEA, created_at)
```

* **Accounts.** `email_verified_at` set means the account is **active**
  (§6.3). An unactivated account can't sign in, can't be shared with, and
  is deleted after `UNACTIVATED_ACCOUNT_TTL_DAYS` if it owns no notes.
* **Who can open a note.** The owner (`notes.owner_id`) and everyone in
  `note_access`: `editor` (view and edit) or `viewer` (view only). Users
  with `notes:all` can open any note. The role `owner` reported by the API
  is derived from `owner_id`; it isn't stored.
* `notes.ydoc` is the compacted Yjs state. `note_updates` holds the updates
  received since the last compaction (`seq > snapshot_seq`).
* `notes.title` and `notes.preview` are a **plain-text projection** written
  at compaction time, so the note list renders without decoding Yjs on the
  server. Only the first 200 characters of the body are kept (a `CHECK`
  enforces it): the full text lives in `ydoc` and nothing else reads it.
* **Normalisation** (migration `006`). Each fact is stored once and only
  where something reads it:
  * ownership only in `notes.owner_id` (no `owner` row in `note_access`);
  * `users.name` is `NULL` unless it differs from the username (readers
    use `coalesce(name, username)`);
  * reset and verification tokens are deleted when used or expired, not
    flagged (no `used_at`);
  * indexes exist only for queries that use them (`notes_owner_idx`,
    `users_verified_email_key`, `users_unactivated_idx`, …).
  * Deliberate derived data: `title` and `preview` (above), and
    `updated_at` / `updated_by` (the latest edit). The server can't derive
    them from Yjs bytes.
* **Created and last edited** (migration `007`). `created_at` is when the
  owner created the note (its creator is `owner_id`). Every stored update
  sets `updated_at` and `updated_by` (the editor's user ID) in the same
  statement that inserts it. `updated_by` is the one fact added: it can't
  be derived, because `note_updates` never recorded an author and
  compaction deletes those rows anyway. The editor's name is never
  copied; readers join `users`. `NULL` means unknown: edits before the
  migration (the owner would be a guess) or a deleted account (`ON DELETE
  SET NULL`). `notes_updated_by_idx` (partial, non-NULL) serves that
  foreign key when users are deleted, including the batched cleanup.
* Deleting a note cascades to its access rows and updates. Deleting a user
  cascades to their sessions, tokens, notes and access rows, and clears
  their `updated_by` on other people's notes.
* Migrations are embedded SQL files applied at startup, guarded by an
  advisory lock (`schema_migrations` table), and logged.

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
* `{"type":"synced","seq","canEdit"}` marks the end of the initial state
  and says whether this connection may edit.
* `{"type":"presence","users":[{id,name}]}` lists who is connected.
* `{"type":"edited","user":{id,name,username}}` says who made the updates
  that follow it. The hub sends it only when the editor changes (never
  to the editor themselves), always just before that editor's update, and
  in the initial state of anyone joining (before `synced`). Clients use
  it for "Edited just now by Bob" without a frame per keystroke batch.
* `{"type":"access","canEdit"}` tells a connected user that the owner
  changed their access; the editor locks or unlocks in place.
* The client sends `{"type":"snapshot","seq","title","preview","state"}`
  (base64 Yjs state, and the first 200 characters of the body) to compact
  the history.

**Viewers** receive everything but send nothing: no updates and no
snapshots.

Close codes: `4003` means access was revoked, the note was deleted, or a
view-only connection sent an edit; `4009` means the note is full. The
client does not auto-reconnect after either.

### 5.2 Server: the hub

There is one `Hub` per note that has at least one connection. Its mutex
serialises all work for that note:

1. **Join.** Check access (HTTP layer) and limits: at most 10 distinct users
   and 3 tabs per user. Load the snapshot and pending updates from the DB
   on first join. Capture the initial frames (snapshot, updates, `synced`)
   *before* the client is visible to broadcasts. Then broadcast presence.
2. **Update.** Refuse it if the client is view-only (`ErrReadOnly`: the
   socket closes with `4003`). Otherwise `INSERT` into `note_updates` (which assigns `seq`), append it
   to memory, ack the sender, and enqueue it to everyone else. Because the
   DB write and the fan-out happen under the same lock, **every client
   receives sequence numbers in increasing order**. If the DB write fails,
   nothing is broadcast and the socket closes, so the client resyncs.
3. **Snapshot.** Accept it only from a client that can edit, and only if
   `snapshot_seq ≤ seq ≤ lastSeq`. In one transaction, replace
   `ydoc`/`title`/`preview` and delete the updates with `seq ≤ snapshot seq`.
4. **Leave.** Remove the client. The last one out discards the hub.
5. **Access change.** `Manager.SetCanEdit` flips a connected user's
   `canEdit` flag (an atomic on the client) and sends them an `access`
   frame, so changing someone between viewer and editor needs no reconnect.

Each client has a 256-frame outbound buffer. A client that falls behind is
disconnected, never waited on, so one slow phone cannot stall nine other
editors.

### 5.3 Client: `collab.js`

* Local edits are batched every 60 ms (`FLUSH_MS`, merged with
  `Y.mergeUpdates`) into one frame. Each frame becomes one database
  `INSERT` (§8.1 *Database writes per edit*).
* The editor's "Saving…/Saved" label is smoothed in the view
  (`views/save-status.js`): "Saved" appears only after saves have settled
  for 500 ms. This is presentation only and doesn't change how often
  updates are sent or stored.
* `seenSeq` is the highest sequence number the client has received, whether
  as an update or an ack. Since frames arrive in order, the local document
  contains **every** update with `seq ≤ seenSeq`.
* After 2.5 s with no edits (and nothing in flight), a client that made local
  edits sends a snapshot covering `seenSeq`.
* **Reconnect and offline.** Edits made while disconnected stay in the Yjs
  document. On reconnect, the client mirrors the server's initial state
  into a scratch document. At `synced`, **only if the two differ**
  (`Y.equalSnapshots` on `Y.snapshot` of each, which compares inserts and
  deletions), it sends `encodeStateAsUpdate(doc, stateVector(serverMirror))`,
  which is exactly what the server is missing. The check matters:
  `encodeStateAsUpdate` always includes the whole delete set, so without it
  every note that ever had text deleted was re-sent, and saved (new
  `updated_at` / `updated_by`), just by being opened. **Opening a note never
  saves it**; the UI test checks this. Backoff is 0.5 s doubling to 10 s,
  with jitter.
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
* **Registration and activation.** Registering needs a username, an email
  and a password, and creates an **inactive** account with no session. The
  account activates when the link emailed to that address is opened
  (§6.3). Until then sign-in answers `403 {code:"not_activated"}` (only
  after the password is checked, so it reveals nothing to strangers), and
  sessions of inactive accounts are never honoured.
* **Identity.** Users sign in with a **username**, which is case-insensitive.
  It must be 3–32 characters from `a-z`, `0-9`, `.`, `_` and `-`, starting
  with a letter or digit. It is enforced by the API and by a DB `CHECK`.
  Usernames are **unique** regardless of case (`citext` with a `UNIQUE`
  constraint), and an unactivated account holds its username until it is
  cleaned up (§6.3).
  * **Live availability.** As the user types on the registration form, it
    asks `GET /api/auth/username-availability` (debounced by 350 ms) and
    shows the answer under the field: a format hint, a specific format
    problem, "@name is available" or "@name is already taken" with up to
    three **free** alternatives that fill the field in one click.
    `auth.UsernameChecker` owns the rules and the suggestions (it checks
    them all in one query), so the browser never duplicates them, and
    registering still returns 409 if the name was taken meanwhile; the form
    then re-checks and shows alternatives. Usernames are public (they are
    how notes are shared), so this reveals nothing new.
  * The **email is private**. Only the user and admins see it, and it is
    used only for activation, email changes and password recovery (§6.3).
  * Sharing works **by username only** (an email is not looked up), and
    collaborator lists show usernames, never emails. Only active accounts
    can be shared with.
  * An email can't be used to sign in.
* **Passwords.** bcrypt, 8–72 characters. Unknown usernames are compared
  against a dummy hash so timing doesn't reveal which accounts exist.
* **Rate limiting.** Login, register, resend-activation, forgot, reset and
  verify-email allow 10 attempts per minute per IP
  (in memory, `AUTH_RATE_PER_MIN`). The username availability check runs
  as people type, so it has a separate bucket of 6× that (60 per minute by
  default) and can't use up anyone's sign-in attempts. Behind the ALB the client IP comes from
  the last `X-Forwarded-For` hop (`TRUST_PROXY=true`).
* **CSRF.** `SameSite=Lax` cookies, and state-changing requests must be
  `application/json` (cross-site forms can't send that without a preflight,
  which is never granted). The WebSocket handshake checks `Origin` against
  `Host` (plus `ALLOWED_ORIGINS`).
* **Authorization.** Every note endpoint and the WebSocket check ownership
  and `note_access`, or the `notes:all` permission (§6.1). Notes you can't
  access return **404**, not 403, so their existence isn't leaked.
  * **Edit vs view.** The owner, editors and `notes:all` users can edit
    (`notes.CanEdit`); viewers can only read. The server enforces it on the
    socket (§5.2), not just in the UI.
  * Only the owner (or an admin) can share, change roles, remove others or
    delete. A collaborator can leave.
* **Revocation is immediate.** Removing a collaborator, deleting a note,
  demoting an admin or deleting a user kicks the affected sockets (close
  `4003`). Changing someone between viewer and editor applies to their open
  editor at once (§5.2). The user type is read from the DB on every request, so type
  changes apply on the next request with no re-login.
* **Headers.** A strict CSP (`default-src 'self'`, no inline script or
  style), `X-Frame-Options: DENY`, `nosniff` and `Referrer-Policy`.
* **Input limits.** JSON bodies are capped at 64 KiB, WebSocket messages at
  4 MiB, titles and the stored preview at 200 characters.
* **Known gap.** The server cannot validate Yjs payloads, so a malicious
  *authorized* editor could corrupt a note they have access to. This is
  accepted in v1 because editors are trusted by the owner (share as
  **Can view** otherwise). Note history (§11) would be the remedy.
* **Logs** never contain passwords, raw tokens, cookies or email addresses
  (§9.1).

### 6.1 User types and RBAC

Each user has a `user_type`, and each type grants a set of **permissions**.
The grants are defined in one table in code (`internal/rbac`). Both server
and client check permissions, never type names, so a feature can be moved
between tiers by editing that table alone.

| Permission | What it allows | std | premium | admin |
|---|---|:-:|:-:|:-:|
| *(baseline)* | Create notes; edit, share and delete your own; edit notes shared with you as an editor, view notes shared as a viewer | ✓ | ✓ | ✓ |
| `notes:all` | Open, edit, share, unshare and delete **any** note | | | ✓ |
| `users:manage` | Admin panel: list all users and notes, change user types, delete users | | | ✓ |

* `premium` currently has the same abilities as `std`. It exists so that
  premium features can be gated by adding a permission and granting it to
  `premium`.
* New users get `std`. The **first admins come from `ADMIN_EMAILS`**: an
  account becomes admin when it **verifies** one of those emails (§6.3), or
  at startup if it already has. Merely registering with the address grants
  nothing. After that, admins change types in the admin panel (`PATCH
  /api/admin/users/{id}`).
* **Lockout guards.** An admin can't remove their own admin rights or
  delete their own account through the API, so at least one admin always
  remains.
* **Audit.** Admin and destructive actions are written to the structured
  log as `msg=audit` with the actor, action and target:
  * `set_user_type`, `delete_user`
  * `delete_note`, `share_note` (with the role), `set_note_role`,
    `unshare_note`
  * `activate_account`, `change_email`, `reset_password`, `promote_admin`

  Audit lines carry the request's `request_id` (§9.1).
* **Adding a permission:**
  1. Add a constant in `internal/rbac`.
  2. Grant it in `grants`.
  3. Check it with `u.Can(...)` or `requirePermission(...)` on the server,
     and `can(...)` in `app.js`. The client gets the list from `/api/me`.
* **Adding a type:** a constant plus a `grants` entry, and a migration that
  widens the `users_user_type_check` constraint.

### 6.2 Forgot password

1. **Request.** `POST /api/auth/forgot {email}` **always** returns the same
   `202` body, and does the work *after* responding. Neither the response
   nor its timing reveals whether the email has an account.
2. **Token.** If an account has **verified** that email (§6.3),
   `auth.PasswordResetter` creates 256
   random bits and stores only their SHA-256 in `password_resets`, expiring
   after `PASSWORD_RESET_TTL_MINUTES` (default 30). The user's older tokens
   are deleted.
   * A **1-minute cooldown** per account stops the endpoint being used to
     flood someone's inbox. Requests during the cooldown look identical to
     the client.
3. **Email.** It contains `APP_BASE_URL/#/reset?token=…`. The token sits in
   the URL *fragment*, which browsers never send to servers, so it doesn't
   reach access logs or `Referer` headers. The email also reminds the user
   of their username, which covers "forgot username" too.
4. **Reset.** `POST /api/auth/reset {token,password}` runs one transaction:
   * Validate that the token exists and is unexpired (with a row lock).
   * Set the new password and delete the account's tokens, which is what
     makes each link single-use.
   * **Delete all of the user's sessions.**

   The server then closes the user's live editing sockets and signs in the
   browser that did the reset. Invalid, used and expired tokens all get
   the same 400.
5. **Delivery** goes through the `mail.Sender` interface:
   * `SMTPSender` handles implicit TLS on 465, STARTTLS on other ports, and
     PLAIN auth, which is never sent unencrypted to a remote host. Amazon
     SES's SMTP endpoint uses it in production.
   * `LogSender` is the fallback when `SMTP_HOST` is unset (development
     only, with a startup warning). Locally, docker-compose runs **Mailpit**
     instead.
6. **Upgrade path.** Migration 003 gave existing accounts a username built
   from their email's local part, made unique with a `_<id>` suffix. They
   can still sign in after a reset, and the reset email tells them their
   username.

### 6.3 Account activation and email verification

**The rule: an email that hasn't been verified proves nothing and grants
nothing.** Verifying the first email **activates** the account.

* **Activation.** A new account can't sign in, receive a session or be
  shared with until its owner opens the link sent to the registration
  email. This proves the email is theirs before it is ever used for
  recovery.
* **Uniqueness.** Only verified emails are unique, enforced by the partial
  index `users_verified_email_key`. Registration never fails because of the
  email, so a squatter can't block the owner, and registration doesn't
  reveal which emails exist. The squatter's account never activates.
* **Recovery.** Password reset looks up only the account that **verified**
  the email (`store.UserByVerifiedEmail`).
* **Admin.** `ADMIN_EMAILS` grants admin only on verification, and at
  startup only to verified accounts.
* **Cleanup.** Accounts that stay unactivated for
  `UNACTIVATED_ACCOUNT_TTL_DAYS` (default 7) and own no notes are deleted by
  the hourly cleanup, which frees their username (for example after a
  mistyped email).

**Flow** (`auth.EmailVerifier`):

1. **Send.** Registration emails `APP_BASE_URL/#/verify?token=…` ("Activate
   your Shared Notes account") after responding. As with resets, the token
   is 256 random bits in the URL fragment, and only its SHA-256 is stored.
   * The token is **bound to the email** it was sent to
     (`email_verifications.email`).
   * Links last `EMAIL_VERIFY_TTL_HOURS` (default 24).
   * **Resend:** the sign-in screen offers "Send a new activation link"
     after a `not_activated` answer. `POST /api/auth/activation
     {username,password}` needs the password, so strangers can't probe
     accounts or flood inboxes, and has a 1-minute per-account cooldown
     (`429`).
2. **Verify.** `POST /api/auth/verify-email {token}` needs no session, so
   the link works in any browser. In one transaction it sets
   `users.email` to the token's email, sets `email_verified_at`, and
   deletes all the user's tokens. It answers `{message, activated}`. If
   another account already verified the email, the unique index rejects
   it with `409`; only the inbox owner can see that, because only they have
   the link.
3. **Change email** (active accounts). `PUT /api/me/email {email,password}`
   requires the current password, so a hijacked session can't redirect
   recovery. It **doesn't change the email yet**: it sends a "Confirm your
   new email" link to the new address, and the current email stays in use
   (for reset too) until that link is opened. A newer change request
   invalidates earlier change links.

**In the UI:** registering shows "We sent an activation link to a•••@…";
signing in early shows the error and the resend button; `#/verify` confirms
the link automatically on load. **Change email** sits in the sidebar.

**Existing accounts.** Migration `004` left them unverified, and migration
`005` signs those out: they must activate (sign in → "Send a new
activation link") before they can use the app. Admins keep their type.

## 7. HTTP API

| Method & path | Who | Purpose |
|---|---|---|
| `GET /api/auth/username-availability?username=` | public | Is the username valid and free? Always `200 {username,available,reason?,message,suggestions?}`: `username` normalized, `reason` `invalid` or `taken`, `message` ready to show, `suggestions` up to 3 free alternatives when taken. `Cache-Control: no-store`. Its own per-IP limit (§6, Rate limiting) |
| `POST /api/auth/register` `{username,email,password,name?}` | public | Create an **inactive** account and email its activation link → `201 {username,message}`, **no session**. `username` and `email` are required; without `name` the username is shown. 409 only for a taken username (§6.3) |
| `POST /api/auth/login` `{username,password}` | public | Sign in → the user. 401 for wrong credentials; `403 {code:"not_activated"}` if the password is right but the account isn't activated |
| `POST /api/auth/activation` `{username,password}` | public | Resend the activation link → `202 {message}`. 401 wrong credentials, 409 already active, 429 within the cooldown |
| `POST /api/auth/verify-email` `{token}` | public | Open an activation or email-change link → `{message,activated}`. 400 for an invalid or expired token, 409 if another account verified the email (§6.3) |
| `POST /api/auth/forgot` `{email}` | public | Always `202 {message}`; emails a reset link if an account has verified that email (§6.2) |
| `POST /api/auth/reset` `{token,password}` | public | Set a new password, revoke all sessions, sign in. 400 if the token is invalid, used or expired |
| `POST /api/auth/logout` | any | End the session |
| `GET /api/me` | user | Current user: `{id,username,email,emailVerified,name,userType,permissions[]}` (login and reset return the same) |
| `PUT /api/me/email` `{email,password}` | user | Request an email change (needs the current password) → `202 {message}`. The link goes to the new address; the email changes when it's opened. 429 within the cooldown |
| `GET /api/notes` | user | Notes I own or that are shared with me (title, preview, role, shared, `createdAt`, `updatedAt`, `updatedBy` `{id,name,username}` or null) |
| `POST /api/notes` | user | Create a note → `{id}` |
| `GET /api/notes/{id}` | owner/collaborator/`notes:all` | Metadata, my role (`owner`, `editor`, `viewer`, or `admin` when access comes only from `notes:all`), `canEdit`, `shared`, `createdAt`, `updatedAt` and `updatedBy` (as in the list) |
| `DELETE /api/notes/{id}` | owner/`notes:all` | Delete the note for everyone |
| `GET /api/notes/{id}/collaborators` | owner/collaborator/`notes:all` | The owner first, then collaborators: `{id,username,name,role}`, with no email |
| `POST /api/notes/{id}/collaborators` `{username,role?}` | owner/`notes:all` | Share with an active user **by username** (a leading `@` is allowed). `role` is `editor` (can view and edit, the default) or `viewer` (can view) |
| `PATCH /api/notes/{id}/collaborators/{userId}` `{role}` | owner/`notes:all` | Change a collaborator between `viewer` and `editor`; applies to their open editor at once |
| `DELETE /api/notes/{id}/collaborators/{userId}` | owner/`notes:all`, or self | Remove someone, or leave |
| `GET /api/notes/{id}/ws` | owner/collaborator/`notes:all` | Live editing, or live viewing for viewers (§5) |
| `GET /api/admin/users?q=` | `users:manage` | All users (up to 500) with type and note counts; searches name and email |
| `PATCH /api/admin/users/{userId}` `{userType}` | `users:manage` | Change a user's type (not your own admin rights) |
| `DELETE /api/admin/users/{userId}` | `users:manage` | Delete a user and every note they own (not yourself) |
| `GET /api/admin/notes?q=` | `users:manage` | All notes (up to 500); searches title, owner name and email |
| `GET /healthz` | public | Liveness plus a DB ping (used by the ALB). Returns `{"ok":true,"version":"<commit SHA or dev>","openNotes":n}`; the deploy workflow waits for `version` to match |

Errors use the shape `{"error":"human readable message","code":"…"}`;
`code` is present only where the client acts on it (`not_activated`).
Every response carries an `X-Request-Id` header matching the server logs.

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

**Database writes per edit.** What each action costs the database:

| Action | DB work |
|---|---|
| Typing (each 60 ms batch of keystrokes) | 1 `INSERT` into `note_updates` |
| Editing pauses for 2.5 s (snapshot) | 1 transaction: update `notes` (`ydoc`, title, preview) and delete the folded `note_updates` rows |
| Opening a note (first editor) | 1 read of the snapshot plus pending updates; later joiners are served from memory |
| Any HTTP request or WebSocket connect | 1 session lookup; access is checked once at connect, not per keystroke |

* **Rates.** Normal typing (5–8 keys/s) has gaps longer than 60 ms, so it is
  about **one `INSERT` per keystroke**, 5–8/s per active typist. Very fast
  typing is capped at about 16/s by the batching. 100 people typing at once
  is roughly 500–800 inserts/s, within the measured ~1,000/s.
* **Levers, if the write rate ever matters:**
  1. *Longer client batching* (`FLUSH_MS` 60 → 250 ms) cuts writes about
     3–4× for normal typing. It's a one-line change, but collaborators see
     text up to ~¼ s later.
  2. *Server-side group commit:* gather the updates that arrive within a few
     milliseconds and write them in one multi-row `INSERT`. Collaborators
     see changes just as fast, and it helps most with many notes active at
     once. The ordering, ack-after-durable and failure rules of §5.2 must be
     kept exactly.

  Neither is needed at 1K DAU (§12).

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

There are exactly two environments. They share nothing: local never points
at production data, mail or AWS resources.

| | Local (development) | Production |
|---|---|---|
| Where | Your machine, `docker compose up --build` | AWS `ap-south-1` (Mumbai), close to users in India |
| URL | http://localhost:8080 | `https://notes.<your domain>` (Route 53 + ACM certificate) |
| App | Built from the working tree | Image `<ECR repo>:<commit SHA>` (immutable tags) |
| Database | Postgres container (volume `pgdata`) | RDS PostgreSQL 17, private |
| Email | Mailpit, inbox at http://localhost:8025 | Amazon SES |
| Logs | `text`, `info` (`debug` via `.env`; `docker compose logs -f app`) | `json`, `info`, CloudWatch Logs |
| Settings | Defaults in `docker-compose.yml`, overrides in an untracked `.env` (template: `.env.example`) | ECS task definition env vars and Secrets Manager |
| Deploys | Rebuild the container | **Actions → Deploy to production → Run workflow** |

**One-button production deploy** (`.github/workflows/deploy.yml`, set up in
DEPLOY_AWS.md Parts 2c and 10):

1. Runs only on demand (`workflow_dispatch`), in the GitHub Environment
   `production`, from `main` or a `v*` tag. One deploy at a time.
2. Checks out with plain `git` in SHA-256 format (`actions/checkout` only
   makes SHA-1 repositories). It fetches the branch or tag's history
   without file contents, so a rollback commit can be given by a full or
   short ID, but must be in that history.
3. Refuses a commit whose CI run (`ci.yml`) hasn't passed.
4. Builds the image with `VERSION=<SHA>` baked in and pushes `:<SHA>` to
   ECR, or reuses it if that tag already exists.
5. Copies the service's current task definition, swaps in the new image,
   registers a new revision and points the service at it. ECS rolls it out
   (with the deployment circuit breaker rolling back a failing task) and the
   workflow waits for the service to be stable.
6. Polls `APP_URL/healthz` until it reports the new `version`, so a green
   run means the new code is serving.

**Short trials and cost safety.** Production can run for just a few days:
almost everything bills by the hour (about $14–18 for 7 days). DEPLOY_AWS.md
makes a budget alert the first setup step (Part 0b) and ends with a full
teardown checklist that covers everything that keeps billing.

**Rollback:** run the same workflow with the `commit` input set to an older
SHA; its image is reused. Migrations only go forward, so rolling back past a
schema change needs care (DEPLOY_AWS.md Part 10c).

**AWS** (step by step in [DEPLOY_AWS.md](DEPLOY_AWS.md)):

```mermaid
flowchart LR
  U[Users] -->|HTTPS/WSS| ALB[Application Load Balancer<br/>ACM certificate]
  ALB -->|HTTP :8080| ECS[ECS Fargate service<br/>1 task · 0.5 vCPU · 1 GB]
  ECS -->|TLS :5432| RDS[(RDS PostgreSQL 17<br/>db.t4g.micro)]
  ECS -. pulls image .-> ECR[ECR]
  ECS -. DB credentials .-> SM[Secrets Manager<br/>RDS-managed secret]
  ECS -. logs .-> CW[CloudWatch Logs]
  ECS -->|SMTP 587 STARTTLS| SES[Amazon SES<br/>activation, email-change + reset email]
  GH[GitHub Actions<br/>Deploy button] -->|OIDC role: push image, new task def revision| ECR
  DNS[Route 53<br/>notes.your domain] -->|Alias| ALB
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
| `AUTH_RATE_PER_MIN` | 10 | Login/register attempts per IP per minute. The username availability check allows 6× this |
| `ALLOWED_ORIGINS` | none | Extra WebSocket origins (comma-separated host patterns) |
| `ADMIN_EMAILS` | none | Comma-separated emails whose account becomes `admin` once it **verifies** the email (§6.1, §6.3) |
| `APP_BASE_URL` | `http://localhost:8080` | Public URL used in emailed links (must be absolute http/https) |
| `PASSWORD_RESET_TTL_MINUTES` | 30 | Lifetime of a reset link |
| `EMAIL_VERIFY_TTL_HOURS` | 24 | Lifetime of an activation or email-change link |
| `UNACTIVATED_ACCOUNT_TTL_DAYS` | 7 | Accounts never activated (and owning no notes) are deleted after this, freeing the username. Must cover the link lifetime |
| `LOG_LEVEL` | `info` | `debug`, `info`, `warn` or `error` (§9.1) |
| `LOG_FORMAT` | `json` | `json` (production, CloudWatch) or `text` (docker-compose uses `text`) |
| `SMTP_HOST` | none | SMTP server. Unset means emails are **not sent**; their links are logged at `debug` only (dev only) |
| `SMTP_PORT` | 587 | 465 = implicit TLS; otherwise STARTTLS when offered |
| `SMTP_USERNAME`, `SMTP_PASSWORD` | none | SMTP credentials (SES SMTP credentials on AWS) |
| `MAIL_FROM` | `Shared Notes <no-reply@localhost>` | Sender; must be a verified identity in SES |

### 9.1 Logging

All server logs go through one `*slog.Logger` built by `internal/logging`
from `LOG_LEVEL` and `LOG_FORMAT` and injected from `main.go`. In
production they are JSON lines on stdout, collected by CloudWatch Logs.

* **Request correlation.** The middleware gives every request an ID
  (reusing a safe upstream `X-Request-Id`), returns it in the
  `X-Request-Id` header, and stores it in the context with
  `logging.With`. After authentication `user_id` is added too. A context
  handler appends these attributes to **every** line logged with that
  context: by handlers, services, the audit log, background email sending
  and the WebSocket for its whole life.
* **Levels.**

| Level | Used for | Examples |
|---|---|---|
| `debug` | Detail for diagnosing a problem; off in production | static file requests, rejected requests and their reason, hub join/leave/load, snapshots saved or ignored, cleanup runs with nothing to do, unsent dev emails |
| `info` | Normal, notable events | startup config summary, migrations applied, one access-log line per API request, registrations, activations, sign-ins and failed sign-ins, emails sent, shares and role changes, live connections opened and closed, `audit` records |
| `warn` | Degraded but recovered | 5xx in the access log, rate limit hits, SMTP not configured |
| `error` | Needs attention | unexpected failures behind a 500, DB errors in the hub, failed email sends, cleanup failures, losing the instance lock, fatal startup errors |

* **Access log.** `msg="http request"` with method, path, status,
  `duration_ms`, client IP, `user_id` and `request_id`. API requests log at
  `info`, static files and `/healthz` at `debug`.
* **Never logged:** passwords, session cookies, raw reset or verification
  tokens, email addresses or note contents. Users are identified by
  `user_id`. The dev-only `LogSender` logs unsent emails (which contain
  links) at `debug` only.
* **Browser.** `web/static/log.js` has the same levels. Only warnings and
  errors show by default; `localStorage.log = "debug"` shows the rest
  (sync connects, reconnects, access changes, API calls with request IDs).
  Uncaught errors are always logged.
* **Adding logs.** Log with the request context (`InfoContext(ctx, …)`)
  so lines carry the request ID; pick the level from the table; keep
  messages constant and put data in attributes.

## 10. Testing

| Layer | What | How |
|---|---|---|
| Unit | Hub ordering, the 10-user cap, compaction rules, kick, failed-write handling, 10 goroutines × 50 concurrent updates in identical order; the RBAC grants table. Password reset with fake store and sender: link, expiry, hashed storage, unknown emails, cooldown, weak passwords. Activation and email change with fakes: hashed tokens, single use, cooldown, the new email applied only on confirmation, superseded change links refused, a second account refused, admin only on verification. Sign-in refused until activation. View-only clients refused by the hub (updates and snapshots) and promoted live. Logging: context attributes, level filtering, config validation. Validators. Email building (encoding, header injection). `SMTPSender` against an in-process SMTP server | `go test -race ./...` |
| End-to-end | Runs the **real browser sync code** (`collab.js` + Yjs) in Node against the running stack. Covers activation (no session at registration, `not_activated` only with the right password, resend needs the password, cooldown), register, login, sharing by username only (not email, not unactivated accounts) and authorization; 10 live editors with the 11th refused; 400 concurrent inserts with none lost; concurrent inserts and deletes converging; revoking a live editor; persistence and compaction with a ≤200-character preview; **view-only sharing** (live view, promote and demote while connected, a forged edit refused with 4003); delete. RBAC: default `std` type, admin bootstrap, an admin opening, editing and sharing an unshared note, the admin APIs refused to std and premium users, immediate type changes, lockout guards, deleting a user along with their notes. Accounts: case-insensitive username login, email not accepted as a login, duplicate username, username format, collaborators never seeing emails. Email squatting: a squatter and the owner both registering one email, only the owner activating, the squatter's link refused with 409 and their account never activating, reset going only to the activated account. Change email: needs the password, nothing changes until the new address confirms, cooldown. Forgot/reset through **Mailpit**: identical responses for unknown emails, the username reminder, cooldown, bad, weak and reused tokens, old sessions revoked | `./test/e2e/run.sh`, with the server started with `ADMIN_EMAILS=admin-e2e@example.com` |
| Unit (services) | `notes.Service` (manage rules, share normalisation and roles, `CanEdit`, role changes applied live, unshare kicks) and `admin.Service` (self-demotion and self-deletion guards, kicks on demotion and deletion) with fake stores; `auth.Accounts` registration and authentication; `apperr` kinds | `go test -race ./...` |
| Browser | Real Chromium (Playwright) against the running stack. Covers the signed-out home page on a phone-sized screen (features, no sideways scrolling, links to register and sign in), registering through the form, sign-in refused until activation and the resend button, activating from the email, creating a note with autosave, sharing by @username as **Can view** (read-only editor updating live) with emails hidden, switching to **Can edit** with the open editor unlocking, live co-editing in two browsers with presence, changing email through the confirmation link, forgot to reset to sign-in, no admin UI for std users, and the admin panel (emails visible to admins, notes search, opening any note). Fails on any console, page or CSP error | `./test/ui/run.sh` (runs in the Playwright Docker image) |
| Load | §8.1 (accounts activated through Mailpit) | `go run ./test/load` |
| CI | Unit and e2e on every push and PR. Both workflows check out with plain `git` (`init --object-format=sha256`), because `actions/checkout` can't fetch a SHA-256 repository | `.github/workflows/ci.yml` |

## 11. Known limitations and future work

* Plain text only. Rich text would be possible with `Y.XmlFragment` and an
  editor such as ProseMirror or Tiptap, but that needs a JS build step.
* Sharing requires the invitee to have registered already (no email
  invitations).
* An account registered with a mistyped email can't be activated or
  recovered; it is deleted after `UNACTIVATED_ACCOUNT_TTL_DAYS` so the
  username can be registered again.
* Changing email doesn't notify the old address. A "your email was
  changed" notice would be a cheap addition.
* There is no version history UI. The update log is compacted away, so
  history would need periodic snapshot retention.
* Rolling deploys cause a short reconnect window (§8.2).
* The note list is capped at 500 entries, with client-side search only.
  Server-side full-text search (Postgres `tsvector`) would come next.
* There are no live cursors of other users yet. Presence only shows avatars.
* Every batched edit is its own `INSERT` (§8.1). Server-side group commit is
  the first optimisation if write volume grows.

## 12. Decision log

| Date | Decision | Reason |
|---|---|---|
| 2026-12-10 | CRDT (Yjs) on the client; the server is a relay plus durable ordered log | Correct concurrent edits for 10 users with a simple server |
| 2026-12-10 | PostgreSQL over SQLite | Managed (RDS), backups, room to grow; the user's choice |
| 2026-12-10 | Monolith with an embedded UI, containerised | User requirement; one artifact to deploy |
| 2026-12-10 | Opaque DB-backed session tokens over JWTs | Instant revocation and logout; no key management |
| 2026-12-10 | Single serving instance enforced by an advisory lock | Correctness of in-memory hubs; capacity is ample for 1K DAU |
| 2026-12-10 | AWS: ECS Fargate + ALB + RDS, set up via a console runbook, with GitHub OIDC for CD | User wants AWS and console steps; no servers to manage; no static keys |
| 2026-12-10 | `users.user_type` (`admin`/`std`/`premium`) with permissions per type in code, instead of an `is_admin` flag | The user's request: leaves room for RBAC on future features (for example premium). Permission checks rather than type checks keep tier changes to one table |
| 2026-12-10 | Grants live in Go code, not in DB tables | Permissions are tied to code paths anyway; versioned and reviewed with the code; no extra queries per request. Moving them to tables is an option if non-engineers need to edit them |
| 2026-12-10 | Admins bootstrapped from `ADMIN_EMAILS` | No chicken-and-egg problem with the first admin, and no special CLI or SQL step on AWS |
| 2026-12-10 | Username-based sign-in; email private, for recovery only | The user's request. It also stops collaborators seeing each other's emails |
| 2026-12-10 | Reset tokens: hashed, single-use, 30 min, carried in the URL fragment, answered identically whether or not the account exists | Standard defences against token leaks, replay and account enumeration |
| 2026-12-10 | SMTP via stdlib behind a `mail.Sender` interface; SES in production, Mailpit in development | Provider-neutral with no SDK; dependency inversion keeps reset logic testable with fakes |
| 2026-12-10 | Code follows SOLID principles (rule in `CLAUDE.md`) | The user's request. New code (for example `auth.PasswordResetter`, `mail.Sender`, `api/account.go`) uses small interfaces, injected dependencies and single-purpose files |
| 2026-12-10 | Refactor into handler, service and store layers, with typed `apperr` errors | Handlers had mixed HTTP, authorization rules and side effects (kicking sockets, audit). Services now own the rules and are unit-tested with fakes, and new transports or screens reuse them unchanged |
| 2026-12-10 | Front end split into ES modules per screen, still without a build step | `app.js` had grown to 500 lines mixing routing, API calls and every view. Native modules keep the no-build, CSP-friendly setup |
| 2026-12-10 | Email verification with uniqueness only among verified emails (a partial unique index); reset and admin rights require a verified email | Fixes email squatting without letting an unverified claim block the real owner. Conflicts surface only at verification, to the inbox owner, so registration doesn't reveal which emails exist |
| 2026-12-10 | Changing email requires the current password | A stolen session alone shouldn't be able to redirect account recovery |
| 2026-12-10 | Existing accounts aren't grandfathered as verified | Their emails were never proven and could have been squatted. Verifying is one click from the in-app prompt |
| 2026-12-10 | Keep 60 ms client batching and one `INSERT` per update | Near-instant co-editing, with every acked edit durable. ~5–8 writes/s per typist is far below measured capacity at 1K DAU. Longer batching or server group commit (§8.1) are the levers if that changes |
| 2026-12-10 | Password Show/Hide toggle added by `render()` for every `input[type=password]`, with the field re-masked on submit | One place covers all current and future password fields. Re-masking keeps browsers' save-password prompts working; the input is named by its label text alone so screen readers don't hear "Show password" in the field name |
| 2026-12-10 | Accounts must be activated by an emailed link before signing in | The user's requirement. It proves the email before it is trusted for recovery, and a squatter's account never becomes usable |
| 2026-12-10 | `not_activated` is returned only after the password is checked; resending needs the username and password | Doesn't reveal which accounts exist or are pending, and strangers can't use resend to flood an inbox |
| 2026-12-10 | Activation is `email_verified_at IS NOT NULL`, not a separate flag | One fact, one column: an account is active exactly when it has a verified email, and email changes keep it verified (below) |
| 2026-12-10 | Email change is pending until confirmed; the old email stays in use | An active account always has a verified email, so it never gets locked out or loses recovery mid-change. The pending address lives only in `email_verifications` |
| 2026-12-10 | Unactivated accounts without notes are deleted after 7 days | Otherwise a mistyped email or abandoned sign-up holds the username forever. Accounts with notes (legacy ones) are kept |
| 2026-12-10 | Viewer/editor roles in `note_access`, enforced in the hub; live role changes by an `access` frame | Hiding the UI isn't enough: a tampered client could still send edits. Switching in place avoids dropping the viewer's connection |
| 2026-12-10 | Empty `role` when sharing means `editor` | Keeps older clients working; the UI always sends a role |
| 2026-12-10 | Normalise the schema (migration `006`): ownership only in `notes.owner_id`, `preview` (200 chars) instead of full `content`, `name` NULL when it equals the username, delete-on-use tokens, drop unused indexes | The user's request: store each fact once and nothing that isn't read. The owner row in `note_access` could disagree with `owner_id`; the full-text copy duplicated `ydoc` for a 160-character preview |
| 2026-12-10 | Keep `title`, `preview` and `updated_at` as derived columns | The server treats Yjs as opaque bytes (§5.4), so it can't compute them on read; they are kept small |
| 2026-12-10 | Logging with stdlib `log/slog`, request and user IDs carried in the context by a wrapping handler | No dependency; every layer logs with `ctx` and gets correlation for free, including the audit log and background email sends. JSON in production for CloudWatch Logs Insights |
| 2026-12-10 | Expected rejections (4xx) at `debug`, the access line at `info`, 5xx at `error` | Production logs stay readable and alarms can key on `level=ERROR`, while debug still explains every refusal |
| 2026-12-10 | Admin access to private notes is logged, not blocked | "Admin has all permissions" was the requirement; the audit log gives accountability |
| 2026-12-10 | Live username availability checked by the server, not by rules copied into the browser | One source of truth for the format and messages; the form just debounces and displays. Suggestions are checked in the same query, so every one offered is free |
| 2026-12-10 | Availability check allowed despite revealing that a username exists | Usernames are already public: sharing is by username and registering a taken one says so. The separate rate limit keeps it from being a fast enumeration tool |
| 2026-12-10 | Send the reconnect "missing" update only when the local and server snapshots differ | A size check (`> 2 bytes`) can't tell "nothing missing" from "only deletions": the delete set is always included. Comparing snapshots is exact and cheap, and keeps offline edits (including offline deletions) syncing |
| 2026-12-10 | A budget alert is the first setup step, and teardown is a complete, ordered checklist with a final check of the bill | The user wanted to run production for 7 days. The ALB, its public IPs and RDS keep billing while the app is stopped, RDS can only be paused for 7 days, and snapshots, secrets and the hosted zone linger after a partial teardown |
| 2026-12-10 | Store the last editor as `notes.updated_by`, beside `updated_at` | The user wanted "edited by whom" on shared notes, without denormalising. It's one fact the server can't derive (updates carry no author and are compacted away); names come from `users` by join. `NULL` for history rather than guessing the owner |
| 2026-12-10 | Announce the editor with an `edited` frame only when it changes, instead of an author field on every update | Keeps the binary update frame and its hot path unchanged, and costs one small frame per change of typist rather than per keystroke batch |
| 2026-12-10 | Name the editor only on shared notes | On a private note it is always you, so "by you" is noise; on shared notes it's the point |
| 2026-12-10 | Sidebar width set through the CSSOM (`style.setProperty("--sidebar-w")`) | The CSP (`style-src 'self'`) forbids `style=""` markup but not the CSSOM, and one custom property keeps the layout itself in `styles.css`. Stored per browser like the theme: a display preference the server doesn't need |
| 2026-12-10 | Reserve space for messages and anchor cards to the top, instead of inserting messages into the flow | The user's request: fields and buttons jumped when an error or suggestions appeared, and a vertically centred card moved at both edges. Reserved slots cost one line of spacing; growth, when unavoidable, only happens below what the user is using |
| 2026-12-10 | Theme choice (System, Light, Dark) stored in the browser, not in the database | It is a per-device display preference, needed before sign-in and before the first paint (no flash). The server stores nothing it doesn't need (normalised-schema rule) |
| 2026-12-10 | Colours as CSS `light-dark()` pairs driven by `color-scheme` | Each colour is written once for both themes, and form controls and scrollbars follow the same choice. A theme override is one `color-scheme` line rather than a duplicated palette |
| 2026-12-10 | Two environments: local (docker compose) and production (AWS Mumbai); no staging | The user's request. Local already mirrors production's stack (Postgres, SMTP via Mailpit); a staging copy would double the AWS bill for a small app |
| 2026-12-10 | Production deploys by a manual button (`workflow_dispatch`), not on every push to `main`; no approval step | The user wants to choose when production changes, with one click. A required-reviewer gate can be added to the `production` environment later without code changes |
| 2026-12-10 | The deploy job runs in a GitHub Environment, and the IAM role trusts only `environment:production` | Only workflows targeting that environment (restricted to `main` and `v*` tags) can assume the AWS role; a PR or other branch can't |
| 2026-12-10 | Images tagged by commit SHA with immutable ECR tags; each deploy registers a task definition revision | Every deploy is traceable to a commit, a tag can't be overwritten, and rollback is redeploying an older SHA. With `:latest` and `--force-new-deployment` the running version was unknowable and rollback impossible |
| 2026-12-10 | Version baked in at build (`-ldflags -X main.version`) and reported by `/healthz` | Lets the workflow prove the new code is live, and lets anyone check what production runs |
| 2026-12-10 | Region `ap-south-1` (Mumbai) and a Route 53 domain | Lowest latency for users across India; Route 53 Alias records and ACM DNS validation work without extra steps |
| 2026-12-10 | Landing on `#/` opens the latest note, or creates one empty note when there are none | An empty screen asked the user to pick or create before doing anything. Creating at most one note keeps it cheap: the new note is then the latest, so later landings reuse it instead of piling up empty notes |
| 2026-12-10 | Check out with plain `git` in the workflows, not `actions/checkout` | `actions/checkout` always creates a SHA-1 repository and can't fetch from a SHA-256 one. A few `git` commands do it, with the job token passed as a one-off header so it isn't stored in `.git/config` |
| 2026-12-10 | The deploy role trusts the ID-based OIDC `sub` (`repo:owner@ID/repo@ID:environment:production`) | It's what this repository presents. The numeric IDs never change, so renaming the repo or account can't hand the role to a new repo with the old name |

## 13. Changelog

* **2026-12-11.** Signing out goes to the home page. The home page is
  also at `#/home`, opened from the sidebar logo while signed in, where it
  shows "Open my notes" and "Sign out" instead of the sign-in and sign-up
  links (§3).

* **2026-12-11.** A home page at `#/` for signed-out visitors presents
  the app's features, with links to create an account or sign in. It
  works on phones and in both themes. The sign-in card's heading is now
  "Sign in" instead of "Welcome back", and its logo links to the home
  page (§3). The UI test checks the page on a phone-sized screen.

* **2026-12-11.** Email deliverability: the sending domain now has a
  DMARC record (`p=none`) and an SES custom MAIL FROM domain
  (`mail.<domain>`, with its MX and SPF records), alongside Easy DKIM, so
  activation and reset emails pass the checks Gmail and Yahoo expect.
  DEPLOY_AWS.md Part 4b, step 1.

* **2026-12-11.** Fix: leaving a note right after its connection closed
  (for example deleting it straight after typing) tried to send the final
  compaction snapshot on the closing WebSocket, which logged a browser
  error and failed the UI test in CI now and then. `sendSnapshot` now
  sends only on an open socket, like `flush` (§5.4); the server compacts
  on a later session as before.

* **2026-12-10.** Deploy: the workflow prints the OIDC identity it
  presents (the token's `sub`, `aud` and `iss` claims and the role ARN,
  never the token) as a notice. That showed this repository's `sub`
  includes the owner's and repository's numeric IDs
  (`repo:atulcodes@50452400/Shared_Notes_App@1490370341:environment:production`),
  so the trust policy in DEPLOY_AWS.md Part 2b now uses it, shown as a
  whole policy. AWS refused the deploy role until then.

* **2026-12-10.** Fix: CI and the deploy workflow failed at checkout on
  every run ("mismatched algorithms: client sha1; server sha256"), because
  `actions/checkout` can't fetch this SHA-256 repository. Both now check
  out with plain `git init --object-format=sha256` + `fetch` (§9, §10).
  Rollback commits can be given by short ID.

* **2026-12-10.** Docs: `DEPLOY_AWS.md` now explains placeholders up
  front and, at every step with any, lists each one, how many times it
  appears and where its value comes from (a table in Part 9b). The
  database secret placeholder is now `<DB_SECRET_ARN>` everywhere.

* **2026-12-10.** The empty "Select a note, or Create a note" screen is
  gone. Signing in (or any visit to `#/`) opens the user's most recently
  edited note, or a new empty note if they have none. Deleting a note
  opens the latest remaining one. The mobile "←" shows the list without
  going through `#/` (§3).

* **2026-12-10.** Times are always shown in 12-hour format with a
  lowercase am/pm ("today at 2:05 pm", tooltip "10 Dec 2026 at 2:05 pm"),
  instead of following the browser locale's clock (§3).

* **2026-12-10.** Fix: opening a note (from the sidebar, a link or a
  reload) no longer saves it. On connect the client re-sent the note's
  delete set as an edit whenever text had ever been deleted, which moved
  "Edited" to "just now" and named the viewer as the editor. It now sends
  only real missing edits (§5.3). Offline edits still sync.
* **2026-12-10.** Short production trials: DEPLOY_AWS.md gains Part 0b
  (budget alert, first), short-trial tips and costs (about $14–18 for 7
  days), and a complete teardown checklist (including Secrets Manager,
  the SES SMTP user, RDS automated backups, the hosted zone and a final
  bill check). Docs only.
* **2026-12-10.** Created and last edited, and by whom: the editor shows
  "Created … · Edited … by …" (live, with exact times on hover) and the
  sidebar "5 min ago by Bob" on shared notes. Migration `007` adds
  `notes.updated_by`; `GET /api/notes` and `GET /api/notes/{id}` return
  `createdAt` and `updatedBy` (and `shared` on the latter); the hub sends
  `edited` frames. Opening a note no longer marks it "just now" in the
  sidebar. Admin lists use the same friendly times.
* **2026-12-10.** Resizable sidebar: drag its edge, or use the keyboard on
  the handle; double-click resets. Remembered per browser.
* **2026-12-10.** No layout shift: error and status messages, username
  suggestions and the editor banner no longer move fields or buttons.
  Sign-in screen errors moved below the button; the auth card and dialogs
  are top-anchored; the username-chars message is shorter so it fits on
  one line.
* **2026-12-10.** Dark mode you can choose: a theme button (on the sign-in
  screens and in the sidebar footer) cycles System → Light → Dark. The
  choice is remembered per browser, applied before the first paint and
  synced across tabs. The palette moved to `light-dark()` pairs; colours
  are unchanged. No server or schema change.
* **2026-12-10.** Live username availability: the registration form says,
  as you type, whether a username is free, explains format problems in
  plain words, and offers up to three free alternatives (one click to use).
  New `GET /api/auth/username-availability`, `auth.UsernameChecker`,
  `store.TakenUsernames`; more specific username validation messages;
  its own per-IP rate limit (6× `AUTH_RATE_PER_MIN`). No schema change:
  usernames were already unique case-insensitively.
* **2026-12-10.** Production and local environments:
  * **One-button deploy.** `deploy.yml` now runs only from **Actions →
    Deploy to production → Run workflow** (optional `commit` input for
    rollback), in the GitHub Environment `production`. It requires green CI,
    builds `:<SHA>` images (ECR tags immutable), registers a new task
    definition revision and waits until `/healthz` reports the new version.
  * **`/healthz`** returns `version` (set at build via `VERSION` build arg).
  * **Production** in `ap-south-1` (Mumbai) behind a domain (Route 53 +
    ACM). DEPLOY_AWS.md gains Part 0 (domain) and Part 10c (deploy and
    rollback); the OIDC trust policy now names
    `environment:production`, and the deploy policy adds
    `ecs:RegisterTaskDefinition`, `ecs:DescribeTaskDefinition`,
    `ecr:DescribeImages` and `iam:PassRole`.
  * **Local** settings template `.env.example` (copy to `.env`).
* **2026-12-10.** Account activation, view-only sharing, normalised schema
  and logging:
  * **Activation.** Registration (username + email required) no longer
    signs in; the account activates from an emailed link. Login answers
    `403 not_activated` until then, with `POST /api/auth/activation` to
    resend (needs the password). Unactivated accounts can't be shared with
    and are deleted after `UNACTIVATED_ACCOUNT_TTL_DAYS` (default 7) if
    they own no notes. Migration `005` signs out unactivated accounts.
  * **Email change** now keeps the current email until the link sent to
    the new address is opened (`PUT /api/me/email` → `202`).
    `POST /api/me/email/verification` and the sidebar verify prompt are
    gone (every signed-in user is verified); **Change email** sits in the
    sidebar.
  * **Sharing** by username with **Can view** (`viewer`) or **Can edit**
    (`editor`); `PATCH /api/notes/{id}/collaborators/{userId}` changes it.
    The hub refuses edits and snapshots from viewers and switches open
    editors in place (`access` frame, `canEdit` in `synced`).
  * **Normalised schema** (migration `006`, §4): no `owner` rows in
    `note_access`, `notes.content` → `notes.preview` (≤200 chars),
    `users.name` NULL when it equals the username, `password_resets.used_at`
    dropped, unused indexes dropped, `notes_owner_idx` added.
  * **Logging** (§9.1): `internal/logging`, `LOG_LEVEL` and `LOG_FORMAT`,
    request IDs (`X-Request-Id`) and user IDs on every line, an access log,
    logs across services, the hub, mail and cleanup; secrets and emails
    never logged (the dev `LogSender` logs links at `debug` only). Audit
    records carry the request context. Browser `log.js`.
  * `apperr` errors can carry a `code`; error bodies include it.
  * Tests: unit, API e2e, UI and load tests updated for all of the above.

* **2026-12-10.** UI: Show/Hide toggle on every password field (sign in,
  register, reset, change email), via `password-reveal.js` applied in
  `render()`. The field is masked again on submit. The UI test covers it.

* **2026-12-10.** Docs: database write path per edit, the rates it produces
  and the options to reduce them (§5.3, §8.1, §11, §12).
* **2026-12-10.** UI: smoother save indicator (`views/save-status.js`).
  While typing it shows one steady "Saving…" with a pulsing dot instead of
  flipping to "Saved" several times a second. "Saved" (green dot) appears
  half a second after edits settle. `collab.js` still reports every state;
  the smoothing is presentation only.
* **2026-12-10.** UI: warm colour scheme (sand sidebar, paper editor,
  terracotta accent, earthy avatar colours) in light and dark, plus accent
  focus rings and a card-style sign-in page. The editor is left-aligned.
* **2026-12-10.** Email verification (fixes "anyone can claim any email at
  sign-up"):
  * Migration `004`: `users.email_verified_at`, email unique only once
    verified, and the `email_verifications` table.
  * `auth.EmailVerifier`, plus `POST /api/auth/verify-email`,
    `PUT /api/me/email` and `POST /api/me/email/verification`.
  * Reset emails and `ADMIN_EMAILS` honour verified emails only.
  * New `apperr.TooManyRequests` (429).
  * UI: the sidebar verify prompt, the change-email dialog, the
    `#/verify` screen, and "unverified" in the admin users list.
  * Fixed the signed-in layout not filling the window height (`#app` had
    no height).
* **2026-12-10.** SOLID refactor (no behaviour change):
  * New service packages `internal/notes` and `internal/admin`, plus
    `internal/apperr` and `internal/audit`.
  * `internal/auth` split into `accounts.go`, `sessions.go` and
    `password.go`; `internal/store` split by area.
  * `internal/api` reduced to thin handlers over consumer-side interfaces;
    `main.go` is the composition root.
  * Password reset now disconnects the user's live sockets and is audited.
  * `web/static/app.js` split into modules (`api.js`, `views/*`, …).
  * Labels no longer wrap the email hint or the "Forgot password?" link, so
    each input's accessible name is exactly its label.
  * New Playwright browser test (`test/ui`).
* **2026-12-10.** Usernames and password reset:
  * Sign-in by username (migration `003`, which backfills existing users),
    with email kept private for recovery.
  * Sharing by username.
  * `/api/auth/forgot` and `/reset`, delivered by SMTP (SES) through
    `internal/mail`, with Mailpit in compose.
  * Auth UI modes for forgot and reset.
  * Fixed a v1 bug: the register form never sent the display name
    (`form.name` resolved to the form's own name attribute).
* **2026-12-10.** Admin and RBAC:
  * `user_type` column (migration `002_user_type.sql`) and `internal/rbac`
    with the `notes:all` and `users:manage` permissions.
  * Admin API and admin panel: users and notes tabs, a type dropdown, and
    deletion.
  * `ADMIN_EMAILS` bootstrap.
  * Audit logging.
  * `/api/me` returns `userType` and `permissions`.
* **2026-12-10.** v1:
  * Auth, notes, sharing.
  * Real-time collaboration (Yjs over WebSocket) with a 10-editor cap.
  * Docker image and compose.
  * CI and the AWS deploy workflow.
  * The AWS console runbook.
