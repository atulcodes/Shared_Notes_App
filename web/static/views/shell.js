// The signed-in layout: sidebar plus main pane.
import { app, avatar, render } from "/dom.js";
import { closeOpenNote } from "/live.js";
import { PERM, can, state } from "/state.js";
import { openChangeEmail } from "/views/email.js";
import { createNote, loadNotes, renderList } from "/views/list.js";
import { signOut } from "/views/session.js";
import { makeSidebarResizable } from "/views/sidebar-resize.js";

export function showShell() {
  const r = render("tpl-shell");
  state.shell = r;
  makeSidebarResizable(r);
  r.meName.textContent = state.me.name;
  r.adminLink.hidden = !can(PERM.MANAGE_USERS);
  r.changeEmail.addEventListener("click", openChangeEmail);
  r.meAvatar.replaceWith(avatar(state.me.name, state.me.id));
  r.newNote.addEventListener("click", createNote);
  r.search.addEventListener("input", () => {
    state.filter = r.search.value.trim().toLowerCase();
    renderList();
  });
  r.logout.addEventListener("click", signOut);
  app.replaceChildren(r.root);
  loadNotes();
  // Keep "5 min ago" in the list true while the app stays open.
  const clock = setInterval(() => (r.root.isConnected ? renderList() : clearInterval(clock)), 60 * 1000);
}

// showInMain puts a view in the main pane. `focused` hides the sidebar on
// small screens (an open note or the admin page).
export function showInMain(node, { focused }) {
  state.shell.main.replaceChildren(node);
  state.shell.root.classList.toggle("has-note", focused);
  renderList();
}

export function showEmpty() {
  closeOpenNote();
  const r = render("tpl-empty");
  r.create.addEventListener("click", createNote);
  showInMain(r.root, { focused: false });
}
