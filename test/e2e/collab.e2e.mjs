// End-to-end test: drives the real browser sync code (web/static/collab.js +
// Yjs) from Node against a running server. Run with: ./test/e2e/run.sh
import assert from "node:assert/strict";

const BASE = process.env.BASE_URL || "http://localhost:8080";
const host = new URL(BASE).host;

// Minimal browser globals that collab.js needs.
globalThis.window = { addEventListener() {}, removeEventListener() {} };
globalThis.location = { protocol: "http:", host };
let cookieForNextSocket = "";
const NodeWS = globalThis.WebSocket;
globalThis.WebSocket = class extends NodeWS {
  constructor(url) { super(url, { headers: { cookie: cookieForNextSocket } }); }
};
const { NoteSession } = await import("/collab.js");

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const rand = (n) => Math.floor(Math.random() * n);
const run = Date.now().toString(36);

async function call(method, path, cookie, body) {
  const res = await fetch(BASE + path, {
    method,
    headers: { ...(body ? { "content-type": "application/json" } : {}), ...(cookie ? { cookie } : {}) },
    body: body ? JSON.stringify(body) : undefined,
  });
  const text = await res.text();
  return { status: res.status, body: text ? JSON.parse(text) : null, cookie: (res.headers.get("set-cookie") || "").split(";")[0] };
}

async function register(i) {
  const r = await call("POST", "/api/auth/register", null, { email: `u${i}-${run}@example.com`, name: `User ${i}`, password: "password123" });
  assert.equal(r.status, 201, JSON.stringify(r.body));
  return { ...r.body, cookie: r.cookie };
}

function open(noteId, u) {
  cookieForNextSocket = u.cookie;
  const ev = { status: "", fatal: null, synced: false, presence: [] };
  const s = new NoteSession(noteId, {
    onStatus: (x) => (ev.status = x),
    onPresence: (p) => (ev.presence = p),
    onSynced: () => (ev.synced = true),
    onFatal: (r) => (ev.fatal = r),
  });
  return { s, ev, u };
}

async function until(pred, what, ms = 15000) {
  const end = Date.now() + ms;
  while (Date.now() < end) { if (pred()) return; await sleep(25); }
  throw new Error(`timeout waiting for ${what}`);
}

// ---- auth & sharing ----
const users = [];
for (let i = 0; i < 12; i++) users.push(await register(i)); // sequential: auth endpoints are rate limited per IP
const [owner] = users;
assert.equal((await call("POST", "/api/auth/login", null, { email: owner.email, password: "nope-nope" })).status, 401);
assert.equal((await call("POST", "/api/auth/register", null, { email: owner.email, name: "x", password: "password123" })).status, 409);

const { body: { id: noteId } } = await call("POST", "/api/notes", owner.cookie, {});
const outsider = users[11];
assert.equal((await call("GET", `/api/notes/${noteId}`, outsider.cookie)).status, 404, "unshared user must not see note");
for (const u of users.slice(1, 11)) {
  assert.equal((await call("POST", `/api/notes/${noteId}/collaborators`, owner.cookie, { email: u.email })).status, 201);
}
assert.equal((await call("POST", `/api/notes/${noteId}/collaborators`, users[1].cookie, { email: outsider.email })).status, 403, "editors cannot share");
console.log("✓ register/login/share/authorization");

// ---- 10 concurrent editors ----
const editors = users.slice(0, 10).map((u) => open(noteId, u));
await until(() => editors.every((e) => e.ev.synced), "10 editors to sync");
await until(() => editors.every((e) => e.ev.presence.length === 10), "presence of 10");

const eleventh = open(noteId, users[10]);
await until(() => eleventh.ev.fatal, "11th editor to be refused");
assert.match(eleventh.ev.fatal, /too many/);
console.log("✓ 10 editors connected, 11th refused:", eleventh.ev.fatal);

editors[0].s.title.insert(0, "Team plan");
// Phase 1: concurrent inserts only, so the exact final length is known.
await Promise.all(editors.map(async ({ s }, idx) => {
  for (let k = 0; k < 40; k++) {
    s.body.insert(rand(s.body.length + 1), String.fromCharCode(97 + idx));
    await sleep(rand(30));
  }
}));
await until(() => editors.every((e) => e.ev.status === "Saved"), "all inserts saved");
await until(() => new Set(editors.map((e) => e.s.body.toString())).size === 1, "convergence after inserts");
assert.equal(editors[0].s.body.length, 400, "no insert lost");
for (let idx = 0; idx < 10; idx++) {
  assert.equal(editors[0].s.body.toString().split(String.fromCharCode(97 + idx)).length - 1, 40, `all 40 chars of editor ${idx}`);
}
console.log("✓ 10 editors × 40 concurrent inserts converged, none lost");

// Phase 2: concurrent mixed inserts/deletes (overlapping deletes apply once).
await Promise.all(editors.map(async ({ s }, idx) => {
  for (let k = 0; k < 30; k++) {
    const t = s.body;
    if (k % 3 === 0 && t.length > 3) t.delete(rand(t.length - 2), 2);
    else t.insert(rand(t.length + 1), String.fromCharCode(65 + idx));
    await sleep(rand(30));
  }
}));
await until(() => editors.every((e) => e.ev.status === "Saved"), "all edits saved");
await until(() => new Set(editors.map((e) => e.s.body.toString())).size === 1, "convergence after mixed edits");
const final = editors[0].s.body.toString();
console.log(`✓ concurrent inserts+deletes converged on all 10 editors (${final.length} chars)`);

// ---- revoke while connected ----
const victim = editors[9];
assert.equal((await call("DELETE", `/api/notes/${noteId}/collaborators/${victim.u.id}`, owner.cookie)).status, 204);
await until(() => victim.ev.fatal, "revoked editor to be disconnected");
console.log("✓ revoked editor kicked:", victim.ev.fatal);

// ---- persistence & compaction ----
editors[0].s.sendSnapshot();
await sleep(500);
for (const e of editors) e.s.close();
await sleep(500);
const reopened = open(noteId, users[3]);
await until(() => reopened.ev.synced, "reopen sync");
assert.equal(reopened.s.body.toString(), final);
assert.equal(reopened.s.title.toString(), "Team plan");
reopened.s.close();
const list = (await call("GET", "/api/notes", users[3].cookie)).body;
const entry = list.find((n) => n.id === noteId);
assert.equal(entry.title, "Team plan");
assert.equal(entry.role, "editor");
console.log("✓ state persisted, title/preview projected to note list");

// ---- delete ----
assert.equal((await call("DELETE", `/api/notes/${noteId}`, users[2].cookie)).status, 403, "editor cannot delete");
assert.equal((await call("DELETE", `/api/notes/${noteId}`, owner.cookie)).status, 204);
assert.equal((await call("GET", `/api/notes/${noteId}`, owner.cookie)).status, 404);
console.log("✓ delete");
console.log("ALL E2E CHECKS PASSED");
process.exit(0);
