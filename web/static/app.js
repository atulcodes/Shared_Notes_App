import { NoteSession, bindText } from "/collab.js";

const app = document.getElementById("app");
const state = { me: null, notes: [], filter: "", session: null, unbind: [], shell: null };

// ---------- permissions (RBAC) ----------
// Mirrors internal/rbac: gate UI on permissions, never on user type.
const PERM = { ALL_NOTES: "notes:all", MANAGE_USERS: "users:manage" };
const USER_TYPES = [["std", "Standard"], ["premium", "Premium"], ["admin", "Admin"]];
const can = (perm) => !!state.me?.permissions?.includes(perm);

// ---------- tiny helpers ----------
async function api(method, path, body) {
  const res = await fetch(path, {
    method,
    headers: body ? { "Content-Type": "application/json" } : {},
    body: body ? JSON.stringify(body) : undefined,
    credentials: "same-origin",
  });
  if (res.status === 204) return null;
  const data = await res.json().catch(() => ({}));
  if (!res.ok) {
    const err = new Error(data.error || `Request failed (${res.status})`);
    err.status = res.status;
    throw err;
  }
  return data;
}

function render(tplId) {
  const node = document.getElementById(tplId).content.firstElementChild.cloneNode(true);
  const refs = { root: node };
  node.querySelectorAll("[data-ref]").forEach((el) => (refs[el.dataset.ref] = el));
  return refs;
}

function el(tag, cls, text) {
  const e = document.createElement(tag);
  if (cls) e.className = cls;
  if (text != null) e.textContent = text;
  return e;
}

function avatar(name, id) {
  const a = el("span", `avatar c${Math.abs(Number(id) || 0) % 6}`, initials(name));
  a.title = name;
  return a;
}
const initials = (n) => n.split(/\s+/).filter(Boolean).slice(0, 2).map((w) => w[0].toUpperCase()).join("") || "?";

const typeLabel = (t) => (USER_TYPES.find(([v]) => v === t) || [t, t])[1];

function timeAgo(iso) {
  const s = (Date.now() - new Date(iso)) / 1000;
  if (s < 60) return "just now";
  if (s < 3600) return `${Math.floor(s / 60)}m ago`;
  if (s < 86400) return `${Math.floor(s / 3600)}h ago`;
  return new Date(iso).toLocaleDateString(undefined, { month: "short", day: "numeric" });
}

// ---------- routing ----------
window.addEventListener("hashchange", route);
route();

async function route() {
  const hash = location.hash.slice(1) || "/";
  const [path, query = ""] = hash.split("?");

  // A reset link works whether or not this browser is signed in.
  if (path === "/reset") {
    closeNote();
    state.shell = null;
    return showAuth("reset", new URLSearchParams(query).get("token") || "");
  }
  if (!state.me) {
    try {
      state.me = await api("GET", "/api/me");
    } catch {
      state.me = null;
    }
  }
  const authMode = path.slice(1);
  if (!state.me) {
    closeNote();
    state.shell = null;
    return showAuth(AUTH_MODES[authMode] ? authMode : "login");
  }
  if (AUTH_MODES[authMode]) return (location.hash = "#/");

  if (!state.shell) showShell();
  state.shell.adminLink.classList.toggle("active", hash === "/admin");
  const m = hash.match(/^\/n\/([0-9a-f-]{36})$/);
  if (m) openNote(m[1]);
  else if (hash === "/admin" && can(PERM.MANAGE_USERS)) showAdmin();
  else showEmpty();
}

// ---------- auth ----------
// Each mode lists the form fields it shows and how it submits.
const AUTH_MODES = {
  login: {
    heading: "Welcome back", sub: "Sign in with your username.",
    fields: ["username", "password"], submit: "Sign in", forgot: true,
    switchText: "New here?", switchLabel: "Create an account", switchTo: "register",
    send: (f) => api("POST", "/api/auth/login", { username: f.elements.username.value, password: f.elements.password.value }),
  },
  register: {
    heading: "Create your account", sub: "Write notes, share them, edit together.",
    fields: ["username", "name", "email", "password"], submit: "Create account", newPassword: true,
    switchText: "Already have an account?", switchLabel: "Sign in", switchTo: "login",
    send: (f) => api("POST", "/api/auth/register", {
      username: f.elements.username.value, name: f.elements.name.value, email: f.elements.email.value, password: f.elements.password.value,
    }),
  },
  forgot: {
    heading: "Forgot your password?",
    sub: "Enter the email on your account. We'll send a link to set a new password, and remind you of your username.",
    fields: ["email"], submit: "Send reset link",
    switchText: "Remembered it?", switchLabel: "Sign in", switchTo: "login",
    send: (f) => api("POST", "/api/auth/forgot", { email: f.elements.email.value }),
    done: (res) => res.message, // stay on the page and show this
  },
  reset: {
    heading: "Choose a new password", sub: "You'll be signed out on all other devices.",
    fields: ["password"], submit: "Set password and sign in", newPassword: true,
    switchText: "", switchLabel: "Back to sign in", switchTo: "login",
    send: (f, token) => api("POST", "/api/auth/reset", { token, password: f.elements.password.value }),
  },
};

function showAuth(mode, token) {
  const cfg = AUTH_MODES[mode];
  const r = render("tpl-auth");
  r.heading.textContent = cfg.heading;
  r.sub.textContent = cfg.sub;
  for (const f of ["username", "name", "email", "password"]) r[`${f}Row`].hidden = !cfg.fields.includes(f);
  r.emailHint.hidden = mode !== "register";
  r.forgotLink.hidden = !cfg.forgot;
  r.form.elements.password.autocomplete = cfg.newPassword ? "new-password" : "current-password";
  r.submit.textContent = cfg.submit;
  r.switchText.textContent = cfg.switchText;
  r.switchLink.textContent = cfg.switchLabel;
  r.switchLink.href = `#/${cfg.switchTo}`;

  const show = (el, msg) => { el.textContent = msg || ""; el.hidden = !msg; };
  if (mode === "reset" && !token) {
    show(r.error, "This reset link is incomplete. Request a new one.");
    r.submit.disabled = true;
  }

  r.form.addEventListener("submit", async (e) => {
    e.preventDefault();
    show(r.error);
    show(r.notice);
    r.submit.disabled = true;
    try {
      const res = await cfg.send(r.form, token);
      if (cfg.done) return show(r.notice, cfg.done(res));
      state.me = res;
      location.hash = "#/";
      route();
    } catch (err) {
      show(r.error, err.message);
    } finally {
      r.submit.disabled = false;
    }
  });
  app.replaceChildren(r.root);
  r.form.elements[cfg.fields[0]].focus();
}

// ---------- shell & list ----------
function showShell() {
  const r = render("tpl-shell");
  state.shell = r;
  r.meName.textContent = state.me.name;
  r.adminLink.hidden = !can(PERM.MANAGE_USERS);
  r.meAvatar.replaceWith(avatar(state.me.name, state.me.id));
  r.newNote.addEventListener("click", createNote);
  r.search.addEventListener("input", () => {
    state.filter = r.search.value.trim().toLowerCase();
    renderList();
  });
  r.logout.addEventListener("click", async () => {
    closeNote();
    await api("POST", "/api/auth/logout", {}).catch(() => {});
    state.me = null;
    state.shell = null;
    location.hash = "#/login";
  });
  app.replaceChildren(r.root);
  loadNotes();
}

async function loadNotes() {
  try {
    state.notes = await api("GET", "/api/notes");
    renderList();
  } catch (err) {
    if (err.status === 401) return signedOut();
  }
}

function renderList() {
  const list = state.shell?.list;
  if (!list) return;
  const active = location.hash.slice(4);
  const f = state.filter;
  const notes = state.notes.filter((n) => !f || n.title.toLowerCase().includes(f) || n.preview.toLowerCase().includes(f));
  if (!notes.length) {
    list.replaceChildren(el("p", "list-empty", f ? "No matching notes." : "No notes yet."));
    return;
  }
  list.replaceChildren(...notes.map((n) => {
    const a = el("a", "note-item" + (n.id === active ? " active" : ""));
    a.href = `#/n/${n.id}`;
    a.append(el("div", "t", n.title || "Untitled"), el("div", "p", n.preview || "No content"));
    const d = el("div", "d", timeAgo(n.updatedAt));
    if (n.role !== "owner") d.append(el("span", "tag", `from ${n.ownerName}`));
    else if (n.shared) d.append(el("span", "tag", "shared"));
    a.append(d);
    return a;
  }));
}

async function createNote() {
  try {
    const { id } = await api("POST", "/api/notes", {});
    state.notes.unshift({ id, title: "", preview: "", role: "owner", ownerName: state.me.name, updatedAt: new Date().toISOString() });
    location.hash = `#/n/${id}`;
  } catch (err) {
    if (err.status === 401) signedOut();
  }
}

function showEmpty() {
  closeNote();
  const r = render("tpl-empty");
  r.create.addEventListener("click", createNote);
  state.shell.main.replaceChildren(r.root);
  state.shell.root.classList.remove("has-note");
  renderList();
}

function signedOut() {
  closeNote();
  state.me = null;
  state.shell = null;
  location.hash = "#/login";
  route();
}

// ---------- editor ----------
function closeNote() {
  state.unbind.forEach((f) => f());
  state.unbind = [];
  state.session?.close();
  state.session = null;
}

async function openNote(id) {
  if (state.session?.noteId === id) return;
  closeNote();
  const shell = state.shell;
  shell.root.classList.add("has-note");
  const r = render("tpl-editor");
  shell.main.replaceChildren(r.root);
  renderList();

  let meta;
  try {
    meta = await api("GET", `/api/notes/${id}`);
  } catch (err) {
    if (err.status === 401) return signedOut();
    r.status.textContent = "";
    r.banner.textContent = err.status === 404 ? "This note doesn't exist or you no longer have access." : err.message;
    r.banner.hidden = false;
    return;
  }
  if (location.hash !== `#/n/${id}`) return; // navigated away meanwhile

  const manage = meta.role === "owner" || can(PERM.ALL_NOTES);
  r.meta.textContent = meta.role === "owner" ? "You own this note"
    : meta.role === "admin" ? `Owned by ${meta.ownerName} · you have access as an admin`
    : `Shared by ${meta.ownerName}`;
  r.del.hidden = !manage;
  r.back.addEventListener("click", () => (location.hash = "#/"));
  r.share.addEventListener("click", () => openShare(meta));
  r.del.addEventListener("click", async () => {
    if (!confirm("Delete this note for everyone? This can't be undone.")) return;
    await api("DELETE", `/api/notes/${id}`).catch((e) => alert(e.message));
    state.notes = state.notes.filter((n) => n.id !== id);
    location.hash = "#/";
  });

  const session = new NoteSession(id, {
    onStatus: (s) => (r.status.textContent = s),
    onPresence: (users) => {
      const others = users.filter((u) => u.id !== state.me.id);
      r.presence.replaceChildren(...others.map((u) => avatar(u.name, u.id)));
      r.presence.title = others.length ? `Also here: ${others.map((u) => u.name).join(", ")}` : "";
    },
    onSynced: () => {
      r.title.disabled = r.body.disabled = false;
      if (!session.title.length && !session.body.length) r.title.focus();
    },
    onFatal: (reason) => {
      r.title.disabled = r.body.disabled = true;
      r.status.textContent = "Disconnected";
      r.banner.textContent = reason;
      r.banner.hidden = false;
    },
  });
  state.session = session;
  state.unbind.push(bindText(session.title, r.title, session.undo), bindText(session.body, r.body, session.undo));

  // Keep the sidebar entry live while editing.
  const syncListEntry = () => {
    const n = state.notes.find((x) => x.id === id);
    if (!n) return;
    n.title = session.title.toString();
    n.preview = session.body.toString().slice(0, 160).replace(/\s+/g, " ");
    n.updatedAt = new Date().toISOString();
    clearTimeout(syncListEntry.t);
    syncListEntry.t = setTimeout(renderList, 300);
  };
  session.doc.on("update", syncListEntry);
  r.title.addEventListener("keydown", (e) => {
    if (e.key === "Enter") { e.preventDefault(); r.body.focus(); }
  });
}

// ---------- sharing ----------
async function openShare(meta) {
  const r = render("tpl-share");
  document.body.append(r.root);
  r.root.addEventListener("close", () => r.root.remove());
  const isOwner = meta.role === "owner" || can(PERM.ALL_NOTES); // may invite & remove people
  r.form.hidden = !isOwner;
  r.hint.textContent = isOwner
    ? "People you invite can view and edit this note in real time."
    : `Only ${meta.ownerName} can invite people.`;

  const showError = (msg) => { r.error.textContent = msg; r.error.hidden = !msg; };

  const refresh = async () => {
    let people;
    try {
      people = await api("GET", `/api/notes/${meta.id}/collaborators`);
    } catch (e) {
      return showError(e.message);
    }
    r.people.replaceChildren(...people.map((p) => {
      const li = el("li");
      const who = el("div", "who");
      who.append(el("div", null, p.id === state.me.id ? `${p.name} (you)` : p.name), el("div", null, `@${p.username}`));
      li.append(avatar(p.name, p.id), who);
      if (p.role === "owner") li.append(el("span", "role", "Owner"));
      else if (isOwner || p.id === state.me.id) {
        const b = el("button", "btn ghost small danger", p.id === state.me.id ? "Leave" : "Remove");
        b.addEventListener("click", async () => {
          try {
            await api("DELETE", `/api/notes/${meta.id}/collaborators/${p.id}`);
            if (p.id === state.me.id) {
              r.root.close();
              state.notes = state.notes.filter((n) => n.id !== meta.id);
              location.hash = "#/";
            } else refresh();
          } catch (e) { showError(e.message); }
        });
        li.append(b);
      } else li.append(el("span", "role", "Editor"));
      return li;
    }));
  };

  r.form.addEventListener("submit", async (e) => {
    e.preventDefault();
    showError("");
    const input = r.form.elements.username;
    try {
      await api("POST", `/api/notes/${meta.id}/collaborators`, { username: input.value });
      input.value = "";
      const n = state.notes.find((x) => x.id === meta.id);
      if (n) n.shared = true;
      refresh();
    } catch (err) { showError(err.message); }
  });

  r.root.showModal();
  if (isOwner) r.form.elements.username.focus();
  refresh();
}

// ---------- admin ----------
function showAdmin() {
  closeNote();
  const shell = state.shell;
  shell.root.classList.add("has-note");
  const r = render("tpl-admin");
  shell.main.replaceChildren(r.root);
  renderList();
  let tab = "users";
  let seq = 0;

  const showError = (msg) => { r.error.textContent = msg; r.error.hidden = !msg; };
  const button = (label, cls, onClick) => {
    const b = el("button", `btn small ${cls}`, label);
    b.addEventListener("click", onClick);
    return b;
  };
  const row = (lead, title, sub, actions) => {
    const li = el("li");
    const main = el("div", "main-col");
    main.append(title, el("div", null, sub));
    const act = el("div", "actions");
    act.append(...actions);
    if (lead) li.append(lead);
    li.append(main, act);
    return li;
  };

  const load = async () => {
    const mine = ++seq;
    showError("");
    const q = encodeURIComponent(r.search.value.trim());
    let items;
    try {
      items = await api("GET", `/api/admin/${tab}?q=${q}`);
    } catch (e) {
      if (e.status === 401) return signedOut();
      return showError(e.message);
    }
    if (mine !== seq) return; // a newer search is in flight
    if (!items.length) return r.rows.replaceChildren(el("li", "list-empty", "Nothing found."));
    r.rows.replaceChildren(...items.map(tab === "users" ? userRow : noteRow));
  };

  const act = (fn) => async () => {
    try { await fn(); load(); } catch (e) { showError(e.message); }
  };

  const userRow = (u) => {
    const title = el("div", null, u.name);
    if (u.userType !== "std") title.append(el("span", `badge ${u.userType}`, typeLabel(u.userType)));
    const sub = `@${u.username} · ${u.email} · joined ${timeAgo(u.createdAt)} · ${u.ownedNotes} owned · ${u.sharedWith} shared with them`;
    const self = u.id === state.me.id;
    const actions = self ? [el("span", "role", "You")] : [
      typeSelect(u),
      button("Delete", "ghost danger", act(async () => {
        if (!confirm(`Delete ${u.name} (@${u.username})? Their ${u.ownedNotes} note(s) will be deleted for everyone.`)) return;
        await api("DELETE", `/api/admin/users/${u.id}`);
        loadNotes(); // their notes may have been in my list
      })),
    ];
    return row(avatar(u.name, u.id), title, sub, actions);
  };

  const typeSelect = (u) => {
    const sel = el("select", "type-select");
    sel.setAttribute("aria-label", `User type for ${u.name}`);
    for (const [value, label] of USER_TYPES) {
      const o = el("option", null, label);
      o.value = value;
      o.selected = value === u.userType;
      sel.append(o);
    }
    sel.addEventListener("change", act(async () => {
      try {
        await api("PATCH", `/api/admin/users/${u.id}`, { userType: sel.value });
      } catch (e) {
        sel.value = u.userType;
        throw e;
      }
    }));
    return sel;
  };

  const noteRow = (n) => {
    const title = el("div", null, n.title || "Untitled");
    const sub = `${n.ownerName} (@${n.ownerUsername}) · ${n.editors} editor${n.editors === 1 ? "" : "s"} · ${timeAgo(n.updatedAt)}`;
    const open = el("a", "btn small ghost", "Open");
    open.href = `#/n/${n.id}`;
    return row(null, title, sub, [
      open,
      button("Delete", "ghost danger", act(async () => {
        if (!confirm(`Delete "${n.title || "Untitled"}" for everyone? This can't be undone.`)) return;
        await api("DELETE", `/api/notes/${n.id}`);
        state.notes = state.notes.filter((x) => x.id !== n.id);
        renderList();
      })),
    ]);
  };

  const select = (t) => {
    tab = t;
    r.tabUsers.classList.toggle("active", t === "users");
    r.tabNotes.classList.toggle("active", t === "notes");
    r.search.placeholder = t === "users" ? "Search username, name or email" : "Search title or owner";
    load();
  };
  r.tabUsers.addEventListener("click", () => select("users"));
  r.tabNotes.addEventListener("click", () => select("notes"));
  r.back.addEventListener("click", () => (location.hash = "#/"));
  let t;
  r.search.addEventListener("input", () => { clearTimeout(t); t = setTimeout(load, 200); });
  select("users");
}
