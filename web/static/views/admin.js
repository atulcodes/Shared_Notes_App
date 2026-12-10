// The admin panel: users and notes tabs. Each tab is data (TABS), so a new
// tab is a new entry, not a change to the panel logic.
import * as api from "/api.js";
import { avatar, button, el, render, showMessage } from "/dom.js";
import { friendlyTime } from "/time.js";
import { closeOpenNote } from "/live.js";
import { USER_TYPES, state, typeLabel } from "/state.js";
import { loadNotes, removeListEntry, renderList } from "/views/list.js";
import { handleAuthError } from "/views/session.js";
import { showInMain } from "/views/shell.js";

function row(lead, title, sub, actions) {
  const li = el("li");
  const main = el("div", "main-col");
  main.append(title, el("div", null, sub));
  const act = el("div", "actions");
  act.append(...actions);
  if (lead) li.append(lead);
  li.append(main, act);
  return li;
}

function typeSelect(u, onChange) {
  const sel = el("select", "type-select");
  sel.setAttribute("aria-label", `User type for ${u.name}`);
  for (const [value, label] of USER_TYPES) {
    const o = el("option", null, label);
    o.value = value;
    o.selected = value === u.userType;
    sel.append(o);
  }
  sel.addEventListener("change", () => onChange(sel));
  return sel;
}

// Each tab: how to fetch, how to render a row. `act` runs an action then reloads.
const TABS = {
  users: {
    placeholder: "Search username, name or email",
    fetch: (search) => api.admin.users(search),
    row: (u, act) => {
      const title = el("div", null, u.name);
      if (u.userType !== "std") title.append(el("span", `badge ${u.userType}`, typeLabel(u.userType)));
      const sub = `@${u.username} · ${u.email}${u.emailVerified ? "" : " (not activated)"} · joined ${friendlyTime(u.createdAt)} · ${u.ownedNotes} owned · ${u.sharedWith} shared with them`;
      if (u.id === state.me.id) return row(avatar(u.name, u.id), title, sub, [el("span", "role", "You")]);
      return row(avatar(u.name, u.id), title, sub, [
        typeSelect(u, (sel) => act(async () => {
          try {
            await api.admin.setUserType(u.id, sel.value);
          } catch (e) {
            sel.value = u.userType;
            throw e;
          }
        })),
        button("Delete", "ghost danger", () => act(async () => {
          if (!confirm(`Delete ${u.name} (@${u.username})? Their ${u.ownedNotes} note(s) will be deleted for everyone.`)) return;
          await api.admin.deleteUser(u.id);
          loadNotes(); // their notes may have been in my list
        })),
      ]);
    },
  },
  notes: {
    placeholder: "Search title or owner",
    fetch: (search) => api.admin.notes(search),
    row: (n, act) => {
      const sub = `${n.ownerName} (@${n.ownerUsername}) · ${n.editors} editor${n.editors === 1 ? "" : "s"} · edited ${friendlyTime(n.updatedAt)}`;
      const open = el("a", "btn small ghost", "Open");
      open.href = `#/n/${n.id}`;
      return row(null, el("div", null, n.title || "Untitled"), sub, [
        open,
        button("Delete", "ghost danger", () => act(async () => {
          if (!confirm(`Delete "${n.title || "Untitled"}" for everyone? This can't be undone.`)) return;
          await api.notes.remove(n.id);
          removeListEntry(n.id);
          renderList();
        })),
      ]);
    },
  },
};

export function showAdmin() {
  closeOpenNote();
  const r = render("tpl-admin");
  showInMain(r.root, { focused: true });
  const tabButtons = { users: r.tabUsers, notes: r.tabNotes };
  let tab = "users";
  let seq = 0; // ignore responses from superseded searches
  const showError = (msg) => showMessage(r.error, msg);

  const load = async () => {
    const mine = ++seq;
    showError("");
    let items;
    try {
      items = await TABS[tab].fetch(r.search.value);
    } catch (e) {
      if (!handleAuthError(e)) showError(e.message);
      return;
    }
    if (mine !== seq) return;
    if (!items.length) return r.rows.replaceChildren(el("li", "list-empty", "Nothing found."));
    r.rows.replaceChildren(...items.map((item) => TABS[tab].row(item, act)));
  };

  const act = async (fn) => {
    try {
      await fn();
      load();
    } catch (e) {
      showError(e.message);
    }
  };

  const select = (t) => {
    tab = t;
    for (const [name, b] of Object.entries(tabButtons)) b.classList.toggle("active", name === t);
    r.search.placeholder = TABS[t].placeholder;
    load();
  };
  for (const [name, b] of Object.entries(tabButtons)) b.addEventListener("click", () => select(name));
  r.back.addEventListener("click", () => (location.hash = "#/"));
  let debounce;
  r.search.addEventListener("input", () => { clearTimeout(debounce); debounce = setTimeout(load, 200); });
  select("users");
}
