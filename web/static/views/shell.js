// The signed-in layout: sidebar plus main pane.
import { app, avatar, el, render } from "/dom.js";
import { closeOpenNote } from "/live.js";
import { PERM, can, state } from "/state.js";
import { openChangeEmail } from "/views/email.js";
import { createNote, loadNotes, renderList } from "/views/list.js";
import { signOut } from "/views/session.js";
import { currentHash, navigate } from "/router.js";
import { makeSidebarResizable } from "/views/sidebar-resize.js";

export function showShell() {
  const r = render("tpl-shell");
  state.shell = r;
  makeSidebarResizable(r);
  r.meName.textContent = state.me.name;
  r.adminLink.hidden = !can(PERM.MANAGE_USERS);
  r.changeEmail.addEventListener("click", openChangeEmail);
  r.meAvatar.replaceWith(avatar(state.me.name, state.me.id));
  r.newNote.addEventListener("click", () => createNote());
  r.search.addEventListener("input", () => {
    state.filter = r.search.value.trim().toLowerCase();
    renderList();
  });
  r.logout.addEventListener("click", signOut);
  app.replaceChildren(r.root);
  state.notesLoaded = loadNotes();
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

// openLatestNote is the landing page ("#/"): it opens the most recently
// edited note in the list, or a new empty one when there are none. It
// replaces "#/" in the history, so Back doesn't bounce back here.
let landing = null;
export function openLatestNote() {
  closeOpenNote();
  showInMain(el("div"), { focused: true });
  landing ??= (async () => {
    try {
      await state.notesLoaded;
      if (!state.me || currentHash() !== "/") return; // signed out or moved on meanwhile
      const latest = state.notes.reduce((a, n) => (!a || Date.parse(n.updatedAt) > Date.parse(a.updatedAt) ? n : a), null);
      if (latest) navigate(`#/n/${latest.id}`, { replace: true });
      else await createNote({ replace: true });
    } finally {
      landing = null;
    }
  })();
}
