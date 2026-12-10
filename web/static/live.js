// Owns the note currently open for live editing (at most one).

let current = null; // { session: NoteSession, cleanups: Function[] }

export function setOpenNote(session, cleanups) {
  closeOpenNote();
  current = { session, cleanups };
}

export const openNoteId = () => current?.session.noteId ?? null;

export function closeOpenNote() {
  if (!current) return;
  current.cleanups.forEach((f) => f());
  current.session.close();
  current = null;
}
