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
    // Expected rejections (invalid form, signed out, not activated, cooldown) are logged by the browser itself.
    if (m.type() === "error" && !/status of (400|401|403|429)/.test(m.text())) problems.push(`${label}: console: ${m.text()}`);
  });
  page.setDefaultTimeout(10000);
  return { ctx, page, username: `${label}_${run}`, email: `${label}-${run}@example.com`, password: "password123" };
}

async function signUp(u, name) {
  await u.page.goto(`${BASE}/#/register`);
  await u.page.getByLabel("Username", { exact: true }).fill(u.username);
  await u.page.getByLabel("Display name (optional)").fill(name);
  await u.page.getByLabel("Email", { exact: true }).fill(u.email);
  const pw = u.page.getByLabel("Password", { exact: true });
  await pw.fill(u.password);
  await u.page.getByRole("button", { name: "Show password" }).click();
  assert.equal(await pw.getAttribute("type"), "text", "Show reveals the password");
  await u.page.getByRole("button", { name: "Create account" }).click();
  await u.page.locator(".notice", { hasText: "activation link" }).waitFor();
  assert.equal(await u.page.getByLabel("Username", { exact: true }).isVisible(), false, "form hidden once registered");
}

async function signIn(u, password = u.password) {
  await u.page.goto(`${BASE}/#/login`);
  await u.page.getByLabel("Username", { exact: true }).fill(u.username);
  await u.page.getByLabel("Password", { exact: true }).fill(password);
  await u.page.getByRole("button", { name: "Sign in" }).click();
}

// openEmailLink opens the link from the newest matching email in u's browser.
async function openEmailLink(u, to, subjectRe) {
  const text = await latestEmailText(to, subjectRe);
  await u.page.goto(text.match(/(http\S+#\/\w+\?token=\S+)/)[1].replace(/^http:\/\/localhost:8080/, BASE));
}

async function activate(u, name) {
  await openEmailLink(u, u.email, /Activate your/);
  await u.page.locator(".notice", { hasText: "is activated" }).waitFor();
  await signIn(u);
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

// ---- home page for signed-out visitors, on a phone ----
{
  const ctx = await browser.newContext({ viewport: { width: 390, height: 844 } });
  const page = await ctx.newPage();
  page.on("pageerror", (e) => problems.push(`landing: page error: ${e.message}`));
  page.on("console", (m) => { if (m.type() === "error" && !/status of 401/.test(m.text())) problems.push(`landing: console: ${m.text()}`); });
  await page.goto(`${BASE}/#/`);
  await page.getByRole("heading", { level: 1, name: /Write together/ }).waitFor();
  assert.equal(await page.locator(".lp-feature").count(), 8, "every feature is listed");
  assert.equal(await page.evaluate(() => document.documentElement.scrollWidth - innerWidth), 0, "no sideways scrolling on a phone");
  assert.ok(await page.getByRole("button", { name: /^Theme: / }).isVisible(), "theme switch on a phone");
  await page.getByRole("link", { name: "Create your free account" }).first().click();
  await page.getByRole("heading", { name: "Create your account" }).waitFor();
  await page.goto(`${BASE}/#/`);
  await page.getByRole("link", { name: "I already have one" }).click();
  await page.getByRole("heading", { name: "Sign in", exact: true }).waitFor();
  assert.equal(await page.getByText("Welcome back").count(), 0, "no \"Welcome back\" for first-time visitors");
  await page.locator(".auth-card a.brand").click(); // the logo goes back home
  await page.locator(".lp-hero").waitFor();
  await ctx.close();
}
console.log("✓ home page: features, phone layout, links to register and sign in; sign-in card says \"Sign in\"");

// ---- register, then activate from the email ----
await signUp(ada, "Ada Lovelace");
await signIn(ada);
await ada.page.locator(".error", { hasText: "isn't activated" }).waitFor();
await ada.page.getByRole("button", { name: "Send a new activation link" }).click();
await ada.page.locator(".error", { hasText: "just sent you an email" }).waitFor(); // cooldown after sign-up
await activate(ada, "Ada Lovelace");
await signUp(bob, "Bob Babbage");
await activate(bob, "Bob Babbage");
console.log("✓ register → can't sign in until activated → activate from email → sign in (password Show toggle)");

// ---- live username availability while registering ----
{
  const c = await newUser("check");
  await c.page.goto(`${BASE}/#/register`);
  const field = c.page.getByLabel("Username", { exact: true });
  const status = c.page.locator("#username-status");
  await status.filter({ hasText: "3–32 characters" }).waitFor(); // hint before typing
  // Nothing below may move when messages appear (layout shift).
  const tops = () => c.page.evaluate(() =>
    [...document.querySelectorAll(".auth-card input, .auth-card .btn.primary")].map((e) => Math.round(e.getBoundingClientRect().top)).join());
  const before = await tops();
  await field.pressSequentially(ada.username.toUpperCase(), { delay: 20 }); // case-insensitive: still taken
  await status.filter({ hasText: `@${ada.username} is already taken` }).waitFor();
  assert.equal(await field.getAttribute("aria-invalid"), "true", "taken marks the field invalid");
  const chips = status.locator(".suggestion");
  assert.ok((await chips.count()) >= 1, "a taken name offers free alternatives");
  assert.equal(await tops(), before, "the taken message and suggestions don't move the form");
  const pick = (await chips.first().textContent()).slice(1);
  await chips.first().click();
  assert.equal(await field.inputValue(), pick, "a suggestion fills the field");
  await status.filter({ hasText: `@${pick} is available` }).waitFor();
  await field.fill("_no");
  await status.filter({ hasText: "Start with a letter or a number" }).waitFor();
  await c.page.getByRole("button", { name: "Create account" }).click();
  await c.page.locator(".error:not([hidden])").waitFor();
  assert.equal(await tops(), before, "a submit error doesn't move the form");
  await c.ctx.close();
}
console.log("✓ username availability: hint, taken (any case) with suggestions, pick one, invalid format; no layout shift");

// ---- theme switch: System → Light → Dark → System, remembered ----
{
  const t = await newUser("theme");
  const page = t.page;
  const theme = () => page.evaluate(() => document.documentElement.dataset.theme || "system");
  const bg = () => page.evaluate(() => getComputedStyle(document.body).backgroundColor);
  await page.emulateMedia({ colorScheme: "light" });
  await page.goto(`${BASE}/#/login`);
  const toggle = page.getByRole("button", { name: /^Theme: / });
  assert.equal(await toggle.getAttribute("aria-label"), "Theme: System. Switch to Light");
  assert.equal(await bg(), "rgb(251, 248, 243)", "system light by default");
  await page.emulateMedia({ colorScheme: "dark" });
  assert.equal(await bg(), "rgb(29, 26, 23)", "System follows the OS into dark");
  await toggle.click();
  assert.equal(await theme(), "light");
  assert.equal(await bg(), "rgb(251, 248, 243)", "Light wins over a dark OS");
  await toggle.click();
  assert.equal(await theme(), "dark");
  await page.emulateMedia({ colorScheme: "light" });
  await page.reload();
  assert.equal(await theme(), "dark", "remembered across reloads, applied before the app loads");
  assert.equal(await bg(), "rgb(29, 26, 23)", "Dark wins over a light OS");
  await page.getByRole("button", { name: /^Theme: / }).click();
  assert.equal(await theme(), "system");
  assert.equal(await page.evaluate(() => localStorage.getItem("theme")), null, "System clears the saved choice");
  await t.ctx.close();
}
console.log("✓ theme switch: System follows the OS, Light/Dark override it and are remembered");

// ---- landing: a new user gets an empty note, ready to type in ----
await ada.page.waitForURL(/#\/n\/[0-9a-f-]{36}$/);
assert.equal(await ada.page.locator(".note-item").count(), 1, "exactly one note is created on landing");
assert.equal(await ada.page.getByLabel("Title", { exact: true }).inputValue(), "");
const firstNote = ada.page.url().split("#/n/")[1];
await ada.page.goto(`${BASE}/#/`); // landing again reuses it instead of piling up empty notes
await ada.page.waitForURL(`${BASE}/#/n/${firstNote}`);
assert.equal(await ada.page.locator(".note-item").count(), 1, "landing again doesn't create another note");
console.log("✓ landing with no notes opens a new empty note (once)");

// ---- write a note ----
await ada.page.getByLabel("Title", { exact: true }).fill("Engine plans");
await ada.page.getByLabel("Note", { exact: true }).fill("Step one: gears.");
await ada.page.locator(".status", { hasText: "Saved" }).waitFor();
await ada.page.locator(".note-item.active .t", { hasText: "Engine plans" }).waitFor(); // debounced refresh
console.log("✓ write in a note, autosave, sidebar updates");

// ---- New note, then deleting it lands on the latest remaining note ----
await ada.page.getByRole("button", { name: "New note" }).click();
await ada.page.waitForURL((u) => /#\/n\//.test(u.hash) && !u.hash.endsWith(firstNote));
await ada.page.getByLabel("Note", { exact: true }).fill("Scratch.");
await ada.page.locator(".status", { hasText: "Saved" }).waitFor();
ada.page.once("dialog", (d) => d.accept());
await ada.page.getByRole("button", { name: "Delete" }).click();
await ada.page.waitForURL(`${BASE}/#/n/${firstNote}`);
await ada.page.waitForFunction(() => document.querySelector("[data-ref=title]")?.value === "Engine plans");
console.log("✓ New note; deleting a note opens the latest remaining one");

// ---- opening a note never saves it (even one with deleted text) ----
{
  const page = ada.page;
  const body = page.getByLabel("Note", { exact: true });
  await body.press("End");
  await page.keyboard.type(" x");
  await page.keyboard.press("Backspace"); // a deletion: the case that used to re-save on open
  await page.keyboard.press("Backspace");
  await page.locator(".status", { hasText: "Saved" }).waitFor();
  await page.waitForTimeout(3000); // past the 2.5 s compaction
  const id = page.url().split("#/n/")[1];
  const edited = async () => (await (await page.request.get(`${BASE}/api/notes/${id}`)).json()).updatedAt;
  const before = await edited();
  await page.reload(); // opens it again from the URL
  await page.locator(".status", { hasText: "Saved" }).waitFor();
  await page.waitForTimeout(1500);
  assert.equal(await edited(), before, "reopening a note doesn't change it");
  await page.goto(`${BASE}/#/`); // lands on the latest note: this one
  await page.waitForURL(`${BASE}/#/n/${id}`);
  await page.locator(".status", { hasText: "Saved" }).waitFor();
  await page.waitForTimeout(1500);
  assert.equal(await edited(), before, "landing on it doesn't change it");
  await page.getByRole("button", { name: "New note" }).click(); // away, then back from the sidebar
  await page.waitForURL((u) => !u.hash.endsWith(id));
  await page.locator(".note-item", { hasText: "Engine plans" }).click();
  await page.locator(".status", { hasText: "Saved" }).waitFor();
  await page.waitForTimeout(1500);
  assert.equal(await edited(), before, "opening it from the sidebar doesn't change it");
}
console.log("✓ opening a note (reload or sidebar) doesn't count as an edit");

// ---- the home page while signed in: from the sidebar logo ----
{
  const page = ada.page;
  await page.locator(".sidebar a.brand").click();
  await page.waitForURL(`${BASE}/#/home`);
  await page.locator(".landing.signed-in").waitFor();
  const visible = (name, role = "link") => page.getByRole(role, { name, exact: true }).first().isVisible();
  assert.equal(await visible("Sign in"), false, "no Sign in while signed in");
  assert.equal(await visible("Get started"), false);
  assert.equal(await visible("Create your free account"), false);
  assert.ok(await visible("Sign out", "button"), "Sign out instead");
  assert.match(await page.locator(".lp-eyebrow", { hasText: "Signed in as" }).textContent(), /Ada Lovelace/);
  await page.getByRole("link", { name: "Open my notes" }).first().click();
  await page.waitForURL(/#\/n\//); // back in the notes, on the latest one
  await page.locator(".note-item", { hasText: "Engine plans" }).click(); // the note the next steps share
  await page.locator(".status", { hasText: "Saved" }).waitFor();
}
console.log("✓ home page while signed in: from the logo, Sign out and Open my notes instead of sign-in links");

// ---- resizable sidebar: drag, keyboard, double-click reset, remembered ----
{
  const page = ada.page;
  const width = () => page.locator(".sidebar").evaluate((e) => Math.round(e.getBoundingClientRect().width));
  const handle = page.getByRole("separator", { name: "Resize sidebar" });
  assert.equal(await width(), 280, "default width");
  const box = await handle.boundingBox();
  await page.mouse.move(box.x + box.width / 2, box.y + 200);
  await page.mouse.down();
  await page.mouse.move(box.x + box.width / 2 + 120, box.y + 200, { steps: 5 });
  await page.mouse.up();
  assert.equal(await width(), 400, "dragging widens it");
  await page.reload();
  await page.locator(".sidebar").waitFor();
  assert.equal(await width(), 400, "the width is remembered");
  await handle.focus();
  await page.keyboard.press("Home");
  assert.equal(await width(), 200, "Home: narrowest");
  await page.keyboard.press("ArrowRight");
  assert.equal(await width(), 216, "arrow keys step it");
  await page.mouse.move(box.x - 5000, box.y); // drag far left: clamped
  await handle.dblclick();
  assert.equal(await width(), 280, "double-click resets it");
  assert.equal(await page.evaluate(() => localStorage.getItem("sidebarWidth")), null, "the default isn't stored");
}
console.log("✓ resizable sidebar: drag, remembered, keyboard, double-click reset");

// ---- share by username, view only ----
await ada.page.getByRole("button", { name: "Share" }).click();
await ada.page.getByLabel("Username to share with").fill(`@${bob.username}`);
await ada.page.getByLabel("Access", { exact: true }).selectOption("viewer");
await ada.page.getByRole("button", { name: "Invite" }).click();
const bobRow = ada.page.locator(".people li", { hasText: `@${bob.username}` });
await bobRow.waitFor();
assert.equal(await bobRow.getByRole("combobox").inputValue(), "viewer");
assert.equal(await ada.page.locator(".people").getByText(bob.email).count(), 0, "emails stay private");
await ada.page.keyboard.press("Escape");

await bob.page.reload();
// The list title is projected at compaction (~2.5 s after typing stops), so find it by owner.
await bob.page.locator(".note-item", { hasText: "from Ada Lovelace" }).click();
const bobBody = bob.page.getByLabel("Note", { exact: true });
await bob.page.waitForFunction(() => document.querySelector("textarea.body")?.value === "Step one: gears.");
await bob.page.locator(".status", { hasText: "View only" }).waitFor();
assert.equal(await bobBody.getAttribute("readonly"), "", "viewers can't type");
await bob.page.locator("[data-ref=meta]", { hasText: "you can view" }).waitFor();
await ada.page.getByLabel("Note", { exact: true }).press("End");
await ada.page.keyboard.type(" Gear ratio 3:1.");
await bob.page.waitForFunction(() => document.querySelector("textarea.body").value.includes("Gear ratio 3:1."));
// Created and last-edited, live, naming the editor on a shared note.
await bob.page.locator("[data-ref=times]", { hasText: /^Created .* · Edited just now by Ada Lovelace$/ }).waitFor();
console.log("✓ share by @username as Can view: read-only editor that updates live; emails hidden");

// ---- the owner switches Bob to Can edit: his open editor unlocks ----
await ada.page.getByRole("button", { name: "Share" }).click();
await bobRow.getByRole("combobox").selectOption("editor");
await bob.page.locator(".status", { hasText: "Saved" }).waitFor();
assert.equal(await bobBody.getAttribute("readonly"), null, "editable without reloading");
await ada.page.keyboard.press("Escape");
await bobBody.click();
await bob.page.keyboard.press("End");
await bob.page.keyboard.type(" Step two: steam.");
await ada.page.waitForFunction(() => document.querySelector("textarea.body").value.includes("Step two: steam."));
await ada.page.locator("[data-ref=times]", { hasText: "Edited just now by Bob Babbage" }).waitFor();
await bob.page.locator("[data-ref=times]", { hasText: "Edited just now by you" }).waitFor();
await ada.page.locator(".note-item", { hasText: "just now by Bob Babbage" }).waitFor(); // sidebar too
await ada.page.locator(".presence .avatar").first().waitFor(); // Ada sees Bob is here
console.log("✓ live co-editing once promoted to Can edit, presence avatars");

// ---- change email: confirmed from the new inbox ----
const adaNewEmail = `ada-new-${run}@example.com`;
await ada.page.getByRole("button", { name: "Change email" }).click();
await ada.page.getByLabel("New email").fill(adaNewEmail);
await ada.page.getByLabel("Current password").fill(ada.password);
await ada.page.getByRole("button", { name: "Send confirmation link" }).click();
await ada.page.locator("dialog .notice", { hasText: `until then ${ada.email} stays in use` }).waitFor();
await ada.page.keyboard.press("Escape");
await openEmailLink(ada, adaNewEmail, /Confirm your new email/);
await ada.page.locator(".notice", { hasText: `Your email is now ${adaNewEmail}` }).waitFor();
await ada.page.getByRole("link", { name: "Continue to Shared Notes" }).click();
await ada.page.locator(".sidebar").waitFor(); // still signed in
console.log("✓ change email: link to the new address, email changes when it's opened");

// ---- forgot / reset password ----
await bob.page.getByRole("button", { name: "Sign out" }).click();
await bob.page.locator(".landing:not(.signed-in)").waitFor(); // signing out goes to the home page
await bob.page.getByRole("link", { name: "Sign in", exact: true }).first().click();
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
await bob.page.getByRole("link", { name: "I already have one" }).click();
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
const activateAdmin = async () => { // admin rights come with activating the ADMIN_EMAILS address
  const t = (await latestEmailText("admin-e2e@example.com", /Activate your/)).match(/#\/verify\?token=(\S+)/)[1];
  assert.ok((await adm.page.request.post(`${BASE}/api/auth/verify-email`, { data: { token: decodeURIComponent(t) } })).ok());
};
if (res.status() === 201) await activateAdmin();
res = await adm.page.request.post(`${BASE}/api/auth/login`, { data: creds });
if (res.status() === 403) { // an account from before activation existed
  await adm.page.request.post(`${BASE}/api/auth/activation`, { data: creds });
  await activateAdmin();
  res = await adm.page.request.post(`${BASE}/api/auth/login`, { data: creds });
}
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
