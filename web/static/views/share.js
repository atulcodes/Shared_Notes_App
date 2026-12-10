// The share dialog: invite by username, list and remove people, or leave.
import * as api from "/api.js";
import { avatar, el, render, showMessage } from "/dom.js";
import { navigate } from "/router.js";
import { PERM, can, state } from "/state.js";
import { removeListEntry, updateListEntry } from "/views/list.js";

function personRow(p, { canRemove, onRemove }) {
  const li = el("li");
  const who = el("div", "who");
  const self = p.id === state.me.id;
  who.append(el("div", null, self ? `${p.name} (you)` : p.name), el("div", null, `@${p.username}`));
  li.append(avatar(p.name, p.id), who);
  if (p.role === "owner") li.append(el("span", "role", "Owner"));
  else if (canRemove || self) {
    const b = el("button", "btn ghost small danger", self ? "Leave" : "Remove");
    b.addEventListener("click", () => onRemove(p));
    li.append(b);
  } else li.append(el("span", "role", "Editor"));
  return li;
}

export function openShare(meta) {
  const r = render("tpl-share");
  document.body.append(r.root);
  r.root.addEventListener("close", () => r.root.remove());
  const manage = meta.role === "owner" || can(PERM.ALL_NOTES); // may invite & remove people
  r.form.hidden = !manage;
  r.hint.textContent = manage
    ? "People you invite can view and edit this note in real time."
    : `Only ${meta.ownerName} can invite people.`;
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

  async function refresh() {
    try {
      const people = await api.notes.collaborators(meta.id);
      r.people.replaceChildren(...people.map((p) => personRow(p, { canRemove: manage, onRemove })));
    } catch (e) {
      showError(e.message);
    }
  }

  r.form.addEventListener("submit", async (e) => {
    e.preventDefault();
    showError("");
    const input = r.form.elements.username;
    try {
      await api.notes.share(meta.id, input.value);
      input.value = "";
      updateListEntry(meta.id, { shared: true });
      refresh();
    } catch (err) {
      showError(err.message);
    }
  });

  r.root.showModal();
  if (manage) r.form.elements.username.focus();
  refresh();
}
