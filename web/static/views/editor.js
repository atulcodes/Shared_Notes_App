// The note editor: live collaborative title and body.
import * as api from "/api.js";
import { NoteSession, bindText } from "/collab.js";
import { avatar, render, showMessage } from "/dom.js";
import { openNoteId, setOpenNote, closeOpenNote } from "/live.js";
import { navigate } from "/router.js";
import { PERM, can, state } from "/state.js";
import { removeListEntry, renderList, updateListEntry } from "/views/list.js";
import { handleAuthError } from "/views/session.js";
import { saveStatus } from "/views/save-status.js";
import { renderTimes } from "/views/note-times.js";
import { openShare } from "/views/share.js";
import { showInMain } from "/views/shell.js";

function describeAccess(meta, canEdit) {
  if (meta.role === "owner") return "You own this note";
  if (meta.role === "admin") return `Owned by ${meta.ownerName} · you have access as an admin`;
  return `Shared by ${meta.ownerName} · ${canEdit ? "you can edit" : "you can view"}`;
}

export async function openNote(id) {
  if (openNoteId() === id) return;
  closeOpenNote();
  const r = render("tpl-editor");
  const setStatus = saveStatus(r.status);
  setStatus("Connecting…");
  showInMain(r.root, { focused: true });

  let meta;
  try {
    meta = await api.notes.get(id);
  } catch (err) {
    if (handleAuthError(err)) return;
    setStatus("");
    showMessage(r.banner, err.status === 404 ? "This note doesn't exist or you no longer have access." : err.message);
    return;
  }
  if (location.hash !== `#/n/${id}`) return; // navigated away meanwhile

  r.meta.textContent = describeAccess(meta, meta.canEdit);
  const me = { id: state.me.id, name: state.me.name, username: state.me.username };
  const showTimes = () => renderTimes(r.times, meta, me);
  showTimes();
  const tick = setInterval(showTimes, 30 * 1000); // "just now" → "1 min ago" …
  // Viewers can read, select and copy, but not type.
  const applyAccess = (canEdit) => {
    r.title.readOnly = r.body.readOnly = !canEdit;
    r.meta.textContent = describeAccess(meta, canEdit);
  };
  applyAccess(meta.canEdit);
  r.del.hidden = !(meta.role === "owner" || can(PERM.ALL_NOTES));
  r.back.addEventListener("click", () => state.shell.root.classList.remove("has-note")); // small screens: show the list
  r.share.addEventListener("click", () => openShare(meta));
  r.del.addEventListener("click", async () => {
    if (!confirm("Delete this note for everyone? This can't be undone.")) return;
    try {
      await api.notes.remove(id);
      removeListEntry(id);
      navigate("#/");
    } catch (e) {
      alert(e.message);
    }
  });
  r.title.addEventListener("keydown", (e) => {
    if (e.key === "Enter") { e.preventDefault(); r.body.focus(); }
  });

  const session = new NoteSession(id, {
    canEdit: meta.canEdit,
    onAccess: applyAccess,
    onStatus: setStatus,
    // A live edit, here (user null) or by someone else: "Edited just now by …".
    onEdited: (user) => {
      meta.updatedAt = new Date().toISOString();
      meta.updatedBy = user || me;
      showTimes();
      updateListEntry(id, { updatedAt: meta.updatedAt, updatedBy: meta.updatedBy });
    },
    onPresence: (users) => {
      const others = users.filter((u) => u.id !== state.me.id);
      r.presence.replaceChildren(...others.map((u) => avatar(u.name, u.id)));
      r.presence.title = others.length ? `Also here: ${others.map((u) => u.name).join(", ")}` : "";
    },
    onSynced: () => {
      r.title.disabled = r.body.disabled = false;
      if (session.canEdit && !session.title.length && !session.body.length) r.title.focus();
    },
    onFatal: (reason) => {
      r.title.disabled = r.body.disabled = true;
      setStatus("Disconnected");
      showMessage(r.banner, reason);
    },
  });

  // Keep the sidebar entry live while editing.
  let refresh;
  const syncListEntry = () => {
    updateListEntry(id, {
      title: session.title.toString(),
      preview: session.body.toString().slice(0, 160).replace(/\s+/g, " "),
    });
    clearTimeout(refresh);
    refresh = setTimeout(renderList, 300);
  };
  session.doc.on("update", syncListEntry);

  setOpenNote(session, [
    bindText(session.title, r.title, session.undo),
    bindText(session.body, r.body, session.undo),
    () => clearTimeout(refresh),
    () => clearInterval(tick),
  ]);
}
