// End-to-end test: drives the real browser sync code (web/static/collab.js +
// Yjs) from Node against a running server. Run with: ./test/e2e/run.sh
import assert from "node:assert/strict";

const BASE = process.env.BASE_URL || "http://localhost:8080";
const MAILPIT = process.env.MAILPIT_URL || "http://localhost:8025";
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
  const r = await call("POST", "/api/auth/register", null, {
    username: `u${i}_${run}`, email: `u${i}-${run}@example.com`, name: `User ${i}`, password: "password123",
  });
  assert.equal(r.status, 201, JSON.stringify(r.body));
  return { ...r.body, cookie: r.cookie };
}

// mailsTo returns the texts of emails to `to` whose subject matches, newest
// first, waiting until there are at least `min`.
async function mailsTo(to, subjectRe, min = 1) {
  for (let i = 0; i < 50; i++) {
    const res = await fetch(`${MAILPIT}/api/v1/search?query=${encodeURIComponent(`to:"${to}"`)}`);
    const { messages = [] } = await res.json();
    const found = messages.filter((m) => subjectRe.test(m.Subject));
    if (found.length >= min) {
      return Promise.all(found.map(async (m) => (await (await fetch(`${MAILPIT}/api/v1/message/${m.ID}`)).json()).Text));
    }
    await sleep(100);
  }
  throw new Error(`no "${subjectRe}" email for ${to}`);
}

// verifyToken returns the token from the newest verification email sent to
// `email` for `username`.
async function verifyToken(email, username) {
  for (let i = 0; i < 50; i++) {
    const text = (await mailsTo(email, /Verify your email/)).find((t) => t.includes(`"${username}"`));
    if (text) return decodeURIComponent(text.match(/#\/verify\?token=(\S+)/)[1]);
    await sleep(100);
  }
  throw new Error(`no verification email for ${username}`);
}

const verify = async (u) => call("POST", "/api/auth/verify-email", null, { token: await verifyToken(u.email, u.username) });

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
assert.equal(owner.username, `u0_${run}`);
assert.equal((await call("POST", "/api/auth/login", null, { username: owner.username, password: "nope-nope" })).status, 401);
assert.equal((await call("POST", "/api/auth/login", null, { username: owner.email, password: "password123" })).status, 401, "email is not a login");
assert.equal((await call("POST", "/api/auth/login", null, { username: owner.username.toUpperCase(), password: "password123" })).status, 200, "usernames are case-insensitive");
const dupUser = await call("POST", "/api/auth/register", null, { username: owner.username, email: `other-${run}@example.com`, password: "password123" });
assert.equal(dupUser.status, 409);
assert.match(dupUser.body.error, /username/);
assert.equal(owner.emailVerified, false, "emails start unverified");
assert.equal((await call("POST", "/api/auth/register", null, { username: "x", email: `x-${run}@example.com`, password: "password123" })).status, 400, "username format");

const { body: { id: noteId } } = await call("POST", "/api/notes", owner.cookie, {});
const outsider = users[11];
assert.equal((await call("GET", `/api/notes/${noteId}`, outsider.cookie)).status, 404, "unshared user must not see note");
for (const u of users.slice(1, 11)) {
  assert.equal((await call("POST", `/api/notes/${noteId}/collaborators`, owner.cookie, { username: u.username })).status, 201);
}
assert.equal((await call("POST", `/api/notes/${noteId}/collaborators`, users[1].cookie, { username: outsider.username })).status, 403, "editors cannot share");
const people = (await call("GET", `/api/notes/${noteId}/collaborators`, users[1].cookie)).body;
assert.ok(people.every((p) => p.username && !("email" in p)), "collaborators never see each other's email");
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

// ---- admin ----
// The server must run with ADMIN_EMAILS=admin-e2e@example.com (see run.sh).
const ADMIN_EMAIL = "admin-e2e@example.com";
let adm = await call("POST", "/api/auth/register", null, { username: "admin-e2e", email: ADMIN_EMAIL, name: "Admin", password: "password123" });
if (adm.status === 201) {
  assert.equal(adm.body.userType, "std", "an unverified ADMIN_EMAILS address grants nothing");
  assert.equal((await verify(adm.body)).status, 200);
  adm = await call("POST", "/api/auth/login", null, { username: "admin-e2e", password: "password123" });
} else {
  adm = await call("POST", "/api/auth/login", null, { username: "admin-e2e", password: "password123" });
}
assert.equal(adm.body.userType, "admin", "verified ADMIN_EMAILS user must be an admin");
assert.deepEqual([...adm.body.permissions].sort(), ["notes:all", "users:manage"]);
assert.equal(users[0].userType, "std", "new users default to std");
assert.deepEqual(users[0].permissions, []);
const admin = { ...adm.body, cookie: adm.cookie };

assert.equal((await call("GET", "/api/admin/users", users[2].cookie)).status, 403, "non-admins can't use admin API");
const asAdmin = await call("GET", `/api/notes/${noteId}`, admin.cookie);
assert.equal(asAdmin.status, 200, "admin can open any note");
assert.equal(asAdmin.body.role, "admin");

const adminSession = open(noteId, admin);
await until(() => adminSession.ev.synced, "admin live sync");
adminSession.s.body.insert(0, "[admin] ");
await until(() => adminSession.ev.status === "Saved", "admin edit saved");
adminSession.s.close();
await sleep(300);
const check = open(noteId, users[3]);
await until(() => check.ev.synced, "editor resync");
assert.ok(check.s.body.toString().startsWith("[admin] "), "admin edit visible to editors");
check.s.close();

assert.equal((await call("POST", `/api/notes/${noteId}/collaborators`, admin.cookie, { username: outsider.username })).status, 201, "admin can share any note");
assert.equal((await call("GET", `/api/notes/${noteId}`, outsider.cookie)).status, 200);
const allNotes = (await call("GET", "/api/admin/notes?q=Team%20plan", admin.cookie)).body;
assert.ok(allNotes.some((n) => n.id === noteId), "admin note search");

const setType = (id, userType) => call("PATCH", `/api/admin/users/${id}`, admin.cookie, { userType });
assert.equal((await setType(users[5].id, "premium")).body.userType, "premium");
assert.equal((await call("GET", "/api/me", users[5].cookie)).body.userType, "premium", "type change is immediate");
assert.equal((await call("GET", "/api/admin/users", users[5].cookie)).status, 403, "premium is not admin");
assert.equal((await setType(users[5].id, "admin")).status, 200);
assert.equal((await call("GET", "/api/admin/users", users[5].cookie)).status, 200, "promoted user is admin immediately");
assert.equal((await setType(users[5].id, "std")).status, 200);
assert.equal((await call("GET", "/api/admin/users", users[5].cookie)).status, 403, "demotion is immediate");
assert.equal((await setType(users[5].id, "root")).status, 400, "unknown type rejected");
assert.equal((await setType(admin.id, "premium")).status, 400, "can't demote self");
assert.equal((await call("DELETE", `/api/admin/users/${admin.id}`, admin.cookie)).status, 400, "can't delete self");

const { body: { id: otherNote } } = await call("POST", "/api/notes", users[4].cookie, {});
assert.equal((await call("DELETE", `/api/admin/users/${users[4].id}`, admin.cookie)).status, 204);
assert.equal((await call("GET", "/api/me", users[4].cookie)).status, 401, "deleted user's session is gone");
assert.equal((await call("GET", `/api/notes/${otherNote}`, admin.cookie)).status, 404, "deleted user's notes are gone");
console.log("✓ admin: open/edit/share any note, list, promote/demote, guards, delete user");

// ---- email verification: nobody can squat an email ----
const victimEmail = `victim-${run}@example.com`;
const signUp = async (username, email) => {
  const r = await call("POST", "/api/auth/register", null, { username, email, password: "password123" });
  assert.equal(r.status, 201, JSON.stringify(r.body));
  return { ...r.body, cookie: r.cookie };
};
const squatter = await signUp(`squat_${run}`, victimEmail);
const emailOwner = await signUp(`victim_${run}`, victimEmail); // an unverified claim doesn't block the owner
assert.equal((await call("POST", "/api/auth/forgot", null, { email: victimEmail })).status, 202);
await sleep(500);
assert.equal((await mailsTo(victimEmail, /Verify your email/, 2)).length, 2, "both sign-ups emailed the inbox owner");
assert.ok(!(await mailsTo(victimEmail, /./)).some((t) => /reset/i.test(t) && /Your username is/.test(t)), "no reset email for an unverified email");
const squatterToken = await verifyToken(victimEmail, squatter.username); // only the inbox owner could read this
const verified = await verify(emailOwner);
assert.equal(verified.status, 200, JSON.stringify(verified.body));
assert.equal((await call("GET", "/api/me", emailOwner.cookie)).body.emailVerified, true);
const late = await call("POST", "/api/auth/verify-email", null, { token: squatterToken });
assert.equal(late.status, 409, "a second account can't verify the same email");
assert.equal((await call("POST", "/api/auth/verify-email", null, { token: squatterToken.slice(1) })).status, 400, "bad token");
assert.equal((await call("POST", "/api/me/email/verification", emailOwner.cookie, {})).status, 409, "already verified");
assert.equal((await call("POST", "/api/me/email/verification", squatter.cookie, {})).status, 429, "resend cooldown");
await call("POST", "/api/auth/forgot", null, { email: victimEmail });
const [resetMail] = await mailsTo(victimEmail, /Reset your/);
assert.match(resetMail, new RegExp(`Your username is: ${emailOwner.username}`), "reset goes to the verified account only");
assert.equal((await call("PUT", "/api/me/email", squatter.cookie, { email: ADMIN_EMAIL, password: "wrong-pass" })).status, 400, "changing email needs the password");
const claimed = await call("PUT", "/api/me/email", squatter.cookie, { email: ADMIN_EMAIL, password: "password123" });
assert.equal(claimed.status, 200);
assert.deepEqual([claimed.body.emailVerified, claimed.body.userType, claimed.body.permissions], [false, "std", []], "claiming the admin email grants nothing");
const fixed = await call("PUT", "/api/me/email", squatter.cookie, { email: `squat-${run}@example.com`, password: "password123" });
assert.equal(fixed.body.email, `squat-${run}@example.com`, "typo fix");
assert.equal((await verify(fixed.body)).status, 200, "the new address verifies");
console.log("✓ email verification: squatting blocked, reset and admin only via verified email, resend cooldown, change email");

// ---- forgot / reset password ----
const forgetful = users[6];
assert.equal((await verify(forgetful)).status, 200);
const forgotRes = await call("POST", "/api/auth/forgot", null, { email: forgetful.email });
assert.equal(forgotRes.status, 202);
const unknownRes = await call("POST", "/api/auth/forgot", null, { email: `nobody-${run}@example.com` });
assert.deepEqual([unknownRes.status, unknownRes.body], [forgotRes.status, forgotRes.body], "same answer for unknown emails");
const [mailText] = await mailsTo(forgetful.email, /Reset your/);
assert.match(mailText, new RegExp(`Your username is: ${forgetful.username}`), "email reminds the username");
const token = decodeURIComponent(mailText.match(/#\/reset\?token=(\S+)/)[1]);
await call("POST", "/api/auth/forgot", null, { email: forgetful.email }); // within cooldown: no second email
await sleep(300);
assert.equal((await mailsTo(forgetful.email, /Reset your/)).length, 1, "cooldown prevents email bombing");

assert.equal((await call("POST", "/api/auth/reset", null, { token: "bogus", password: "new-password-1" })).status, 400);
assert.equal((await call("POST", "/api/auth/reset", null, { token, password: "short" })).status, 400, "weak password rejected");
const reset = await call("POST", "/api/auth/reset", null, { token, password: "new-password-1" });
assert.equal(reset.status, 200);
assert.equal(reset.body.username, forgetful.username, "signed in after reset");
assert.equal((await call("GET", "/api/me", forgetful.cookie)).status, 401, "old sessions revoked");
assert.equal((await call("GET", "/api/me", reset.cookie)).status, 200);
assert.equal((await call("POST", "/api/auth/reset", null, { token, password: "another-pass-2" })).status, 400, "link is single-use");
assert.equal((await call("POST", "/api/auth/login", null, { username: forgetful.username, password: "password123" })).status, 401);
assert.equal((await call("POST", "/api/auth/login", null, { username: forgetful.username, password: "new-password-1" })).status, 200);
console.log("✓ forgot/reset password via email (Mailpit), single-use, sessions revoked");

// ---- delete ----
assert.equal((await call("DELETE", `/api/notes/${noteId}`, users[2].cookie)).status, 403, "editor cannot delete");
assert.equal((await call("DELETE", `/api/notes/${noteId}`, owner.cookie)).status, 204);
assert.equal((await call("GET", `/api/notes/${noteId}`, owner.cookie)).status, 404);
console.log("✓ delete");
console.log("ALL E2E CHECKS PASSED");
process.exit(0);
