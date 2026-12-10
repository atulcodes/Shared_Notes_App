// The share dialog: invite by username with "Can edit" or "Can view",
// change or remove people's access, or leave a note shared with you.
import * as api from "/api.js";
import { avatar, el, render, showMessage } from "/dom.js";
import { navigate } from "/router.js";
import { PERM, can, state } from "/state.js";
import { removeListEntry, updateListEntry } from "/views/list.js";

const ROLE_LABELS = { owner: "Owner", editor: "Can edit", viewer: "Can view" };

function roleSelect(p, onRoleChange) {
  const select = el("select", "role-select");
  select.setAttribute("aria-label", `Access for @${p.username}`);
  for (const role of ["editor", "viewer"]) {
    const o = el("option", null, ROLE_LABELS[role]);
    o.value = role;
    o.selected = p.role === role;
    select.append(o);
  }
  select.addEventListener("change", () => onRoleChange(p, select.value, select));
  return select;
}

function personRow(p, { manage, onRemove, onRoleChange }) {
  const li = el("li");
  const who = el("div", "who");
  const self = p.id === state.me.id;
  who.append(el("div", null, self ? `${p.name} (you)` : p.name), el("div", null, `@${p.username}`));
  li.append(avatar(p.name, p.id), who);
  if (p.role === "owner") {
    li.append(el("span", "role", ROLE_LABELS.owner));
    return li;
  }
  if (manage) li.append(roleSelect(p, onRoleChange));
  else li.append(el("span", "role", ROLE_LABELS[p.role]));
  if (manage || self) {
    const b = el("button", "btn ghost small danger", self ? "Leave" : "Remove");
    b.addEventListener("click", () => onRemove(p));
    li.append(b);
  }
  return li;
}

export function openShare(meta) {
  const r = render("tpl-share");
  document.body.append(r.root);
  r.root.addEventListener("close", () => r.root.remove());
  const manage = meta.role === "owner" || can(PERM.ALL_NOTES); // may invite, change and remove people
  r.form.hidden = !manage;
  r.hint.textContent = manage
    ? "Share by username. People who can edit change the note with you in real time; people who can view see it update live."
    : `Only ${meta.ownerName} can invite people or change access.`;
  const showError = (msg) => showMessage(r.error, msg);

  const onRemove = async (p) => {
    try {
      await api.notes.unshare(meta.id, p.id);
      if (p.id !== state.me.id) return refresh();
      r.root.close(); // left the note
      removeListEntry(meta.id);
      navigate("#/");
    } catch (e) {
      showError(e.message);
    }
  };

  const onRoleChange = async (p, role, select) => {
    showError("");
    try {
      await api.notes.setRole(meta.id, p.id, role);
      p.role = role;
    } catch (e) {
      select.value = p.role; // put it back
      showError(e.message);
    }
  };

  async function refresh() {
    try {
      const people = await api.notes.collaborators(meta.id);
      meta.shared = people.length > 1; // the open note now names its editors (or stops)
      updateListEntry(meta.id, { shared: meta.shared });
      r.people.replaceChildren(...people.map((p) => personRow(p, { manage, onRemove, onRoleChange })));
    } catch (e) {
      showError(e.message);
    }
  }

  r.form.addEventListener("submit", async (e) => {
    e.preventDefault();
    showError("");
    const { username, role } = r.form.elements;
    try {
      await api.notes.share(meta.id, username.value, role.value);
      username.value = "";
      refresh();
    } catch (err) {
      showError(err.message);
    }
  });

  r.root.showModal();
  if (manage) r.form.elements.username.focus();
  refresh();
}
