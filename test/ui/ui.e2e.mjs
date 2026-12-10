// Browser end-to-end test: drives the real UI in Chromium (Playwright).
// Run with ./test/ui/run.sh against a running stack.
import assert from "node:assert/strict";
import { chromium } from "playwright";

const BASE = process.env.BASE_URL || "http://localhost:8080";
const MAILPIT = process.env.MAILPIT_URL || "http://localhost:8025";
const run = Date.now().toString(36);
const browser = await chromium.launch();
const problems = [];

async function newUser(label) {
  const ctx = await browser.newContext();
  const page = await ctx.newPage();
  page.on("pageerror", (e) => problems.push(`${label}: page error: ${e.message}`));
  page.on("console", (m) => {
    // A 401 from /api/me is how the app learns it's signed out; the browser logs it.
    if (m.type() === "error" && !/status of 401/.test(m.text())) problems.push(`${label}: console: ${m.text()}`);
  });
  page.setDefaultTimeout(10000);
  return { ctx, page, username: `${label}_${run}`, email: `${label}-${run}@example.com`, password: "password123" };
}

async function register(u, name) {
  await u.page.goto(`${BASE}/#/register`);
  await u.page.getByLabel("Username", { exact: true }).fill(u.username);
  await u.page.getByLabel("Display name (optional)").fill(name);
  await u.page.getByLabel("Email", { exact: true }).fill(u.email);
  const pw = u.page.getByLabel("Password", { exact: true });
  await pw.fill(u.password);
  await u.page.getByRole("button", { name: "Show password" }).click();
  assert.equal(await pw.getAttribute("type"), "text", "Show reveals the password");
  await u.page.getByRole("button", { name: "Create account" }).click();
  await u.page.locator(".sidebar").waitFor();
  assert.equal(await u.page.locator(".me").textContent(), name, "display name from the form is saved");
}

async function latestEmailText(to, subjectRe) {
  for (let i = 0; i < 50; i++) {
    const res = await fetch(`${MAILPIT}/api/v1/search?query=${encodeURIComponent(`to:"${to}"`)}`);
    const { messages = [] } = await res.json();
    const m = messages.find((x) => subjectRe.test(x.Subject));
    if (m) return (await (await fetch(`${MAILPIT}/api/v1/message/${m.ID}`)).json()).Text;
    await new Promise((r) => setTimeout(r, 100));
  }
  throw new Error(`no "${subjectRe}" email for ${to}`);
}

const ada = await newUser("ada");
const bob = await newUser("bob");

// ---- register both, sign-in validation ----
await register(ada, "Ada Lovelace");
await register(bob, "Bob Babbage");
console.log("✓ register through the form (display name kept, password Show toggle)");

// ---- create and write a note ----
await ada.page.getByRole("button", { name: "New note" }).click();
await ada.page.getByLabel("Title", { exact: true }).fill("Engine plans");
await ada.page.getByLabel("Note", { exact: true }).fill("Step one: gears.");
await ada.page.locator(".status", { hasText: "Saved" }).waitFor();
await ada.page.locator(".note-item.active .t", { hasText: "Engine plans" }).waitFor(); // debounced refresh
console.log("✓ create note, autosave, sidebar updates");

// ---- share by username ----
await ada.page.getByRole("button", { name: "Share" }).click();
await ada.page.getByLabel("Username to share with").fill(`@${bob.username}`);
await ada.page.getByRole("button", { name: "Invite" }).click();
await ada.page.locator(".people li", { hasText: `@${bob.username}` }).waitFor();
assert.equal(await ada.page.locator(".people").getByText(bob.email).count(), 0, "emails stay private");
await ada.page.keyboard.press("Escape");
console.log("✓ share by @username; collaborator emails hidden");

// ---- live co-editing ----
await bob.page.reload();
// The list title is projected at compaction (~2.5 s after typing stops), so find it by owner.
await bob.page.locator(".note-item", { hasText: "from Ada Lovelace" }).click();
const bobBody = bob.page.getByLabel("Note", { exact: true });
await assert.doesNotReject(async () => {
  await bob.page.waitForFunction(() => document.querySelector("textarea.body")?.value === "Step one: gears.");
});
await bobBody.click();
await bob.page.keyboard.press("End");
await bob.page.keyboard.type(" Step two: steam.");
await ada.page.waitForFunction(() => document.querySelector("textarea.body").value.includes("Step two: steam."));
await ada.page.locator(".presence .avatar").first().waitFor(); // Ada sees Bob is here
console.log("✓ live co-editing in two browsers, presence avatars");

// ---- verify email from the sidebar prompt; change email in the dialog ----
const bar = (u) => u.page.locator(".verify-bar");
assert.match(await bar(bob).textContent(), new RegExp(bob.email.replace(/\./g, "\\.")), "unverified users are prompted");
const verifyText = await latestEmailText(bob.email, /Verify your email/);
const verifyLink = verifyText.match(/(http\S+#\/verify\?token=\S+)/)[1].replace(/^http:\/\/localhost:8080/, BASE);
await bob.page.goto(verifyLink);
await bob.page.locator(".notice", { hasText: "your email is verified" }).waitFor();
await bob.page.getByRole("link", { name: "Continue to Shared Notes" }).click();
await bob.page.locator(".sidebar").waitFor();
assert.equal(await bar(bob).isVisible(), false, "prompt gone once verified");

const adaNewEmail = `ada-new-${run}@example.com`;
await ada.page.getByRole("button", { name: "Change email" }).click();
await ada.page.getByLabel("New email").fill(adaNewEmail);
await ada.page.getByLabel("Current password").fill(ada.password);
await ada.page.getByRole("button", { name: "Save and send link" }).click();
await bar(ada).locator(".verify-msg", { hasText: `We sent a verification link to ${adaNewEmail}` }).waitFor();
assert.equal(await bar(ada).locator("strong").textContent(), adaNewEmail);
await latestEmailText(adaNewEmail, /Verify your email/);
console.log("✓ verify email via emailed link; change email re-sends verification");

// ---- forgot / reset password ----
await bob.page.getByRole("button", { name: "Sign out" }).click();
await bob.page.getByRole("link", { name: "Forgot password?" }).click();
await bob.page.getByLabel("Email", { exact: true }).fill(bob.email);
await bob.page.getByRole("button", { name: "Send reset link" }).click();
await bob.page.locator(".notice").waitFor();
const mailText = await latestEmailText(bob.email, /Reset your/);
assert.match(mailText, new RegExp(`Your username is: ${bob.username}`));
const link = mailText.match(/(http\S+#\/reset\?token=\S+)/)[1].replace(/^http:\/\/localhost:8080/, BASE);
await bob.page.goto(link);
await bob.page.getByLabel("Password", { exact: true }).fill("brand-new-pass");
await bob.page.getByRole("button", { name: "Set password and sign in" }).click();
await bob.page.locator(".sidebar").waitFor();
await bob.page.getByRole("button", { name: "Sign out" }).click();
await bob.page.getByLabel("Username", { exact: true }).fill(bob.username.toUpperCase());
await bob.page.getByLabel("Password", { exact: true }).fill("brand-new-pass");
await bob.page.getByRole("button", { name: "Sign in" }).click();
await bob.page.locator(".sidebar").waitFor();
console.log("✓ forgot password email → reset link → sign in with new password");

// ---- non-admins see no admin UI ----
assert.equal(await ada.page.locator(".admin-link").isVisible(), false);
console.log("✓ admin link hidden for standard users");

// ---- admin panel (server runs with ADMIN_EMAILS=admin-e2e@example.com) ----
const adm = await newUser("admin");
const creds = { username: "admin-e2e", password: "password123" };
let res = await adm.page.request.post(`${BASE}/api/auth/register`, { data: { ...creds, email: "admin-e2e@example.com", name: "Admin" } });
if (res.status() === 201) { // fresh database: admin rights come with verifying the email
  const t = (await latestEmailText("admin-e2e@example.com", /Verify your email/)).match(/#\/verify\?token=(\S+)/)[1];
  assert.ok((await adm.page.request.post(`${BASE}/api/auth/verify-email`, { data: { token: decodeURIComponent(t) } })).ok());
}
if (res.status() === 409) res = await adm.page.request.post(`${BASE}/api/auth/login`, { data: creds });
assert.ok(res.ok(), `admin sign-in: ${res.status()}`);
await adm.page.goto(`${BASE}/#/`);
await adm.page.locator(".admin-link").click();
const rows = adm.page.locator("[data-ref=rows] li");
await rows.filter({ hasText: `@${ada.username}` }).waitFor();
await adm.page.getByPlaceholder("Search username, name or email").fill(bob.username);
await rows.filter({ hasText: bob.email }).waitFor(); // admins see emails
await adm.page.getByRole("tab", { name: "Notes", exact: true }).click();
await adm.page.getByPlaceholder("Search title or owner").fill("Engine plans");
await rows.filter({ hasText: `@${ada.username}` }).getByRole("link", { name: "Open" }).click();
await adm.page.locator("[data-ref=meta]", { hasText: "as an admin" }).waitFor();
console.log("✓ admin panel: users with emails, notes search, open any note");

await browser.close();
assert.deepEqual(problems, [], "no page errors, console errors or CSP violations");
console.log("ALL UI CHECKS PASSED");
