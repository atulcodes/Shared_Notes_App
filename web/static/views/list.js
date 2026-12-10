// The sidebar note list.
import * as api from "/api.js";
import { el, timeAgo } from "/dom.js";
import { navigate } from "/router.js";
import { state } from "/state.js";
import { handleAuthError } from "/views/session.js";

export async function loadNotes() {
  try {
    state.notes = await api.notes.list();
    renderList();
  } catch (err) {
    handleAuthError(err);
  }
}

export function renderList() {
  const list = state.shell?.list;
  if (!list) return;
  const active = location.hash.slice(4); // "#/n/<id>"
  const f = state.filter;
  const shown = state.notes.filter((n) => !f || n.title.toLowerCase().includes(f) || n.preview.toLowerCase().includes(f));
  if (!shown.length) {
    list.replaceChildren(el("p", "list-empty", f ? "No matching notes." : "No notes yet."));
    return;
  }
  list.replaceChildren(...shown.map((n) => {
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

export async function createNote() {
  try {
    const { id } = await api.notes.create();
    state.notes.unshift({ id, title: "", preview: "", role: "owner", ownerName: state.me.name, updatedAt: new Date().toISOString() });
    navigate(`#/n/${id}`);
  } catch (err) {
    handleAuthError(err);
  }
}

// updateListEntry patches one note's sidebar entry (e.g. while editing).
export function updateListEntry(id, patch) {
  const n = state.notes.find((x) => x.id === id);
  if (n) Object.assign(n, patch);
}

export function removeListEntry(id) {
  state.notes = state.notes.filter((n) => n.id !== id);
}
