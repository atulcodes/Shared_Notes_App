// "Created … · Edited … by …" for a note, in the editor and the sidebar.
// Who edited is named on shared notes only (on a private note it is always
// you), as "you" or by display name; exact times are in tooltips.
import { friendlyTime, fullTime } from "/time.js";

// isShared: anyone besides the owner can open the note.
export const isShared = (note) => note.shared || note.role !== "owner";

// editorName is how the latest editor is named, or "" when not worth
// saying (unknown, or you on a private note). Someone else's edit is
// always named: it means the note is shared, whatever we last heard.
export function editorName(note, me) {
  const by = note.updatedBy;
  if (!by) return "";
  if (by.id !== me.id) return by.name;
  return isShared(note) ? "you" : "";
}

// tooltip is the exact story, for hovering.
export function timesTooltip(note, me) {
  const by = note.updatedBy;
  const who = by ? ` by ${by.id === me.id ? "you" : `${by.name} (@${by.username})`}` : "";
  return `Created ${fullTime(note.createdAt)}\nLast edited ${fullTime(note.updatedAt)}${who}`;
}

// neverEdited: nobody has typed in it since it was created.
const neverEdited = (note) => !note.updatedBy && Math.abs(new Date(note.updatedAt) - new Date(note.createdAt)) < 2000;

// renderTimes fills el with "Created <time> · Edited <time> by <name>".
export function renderTimes(el, note, me) {
  const t = (iso, cls) => {
    const node = document.createElement("time");
    node.className = cls;
    node.dateTime = iso;
    node.textContent = friendlyTime(iso);
    node.title = fullTime(iso);
    return node;
  };
  const parts = ["Created ", t(note.createdAt, "created")];
  if (neverEdited(note)) return el.replaceChildren(...parts);
  parts.push(" · Edited ", t(note.updatedAt, "edited"));
  const who = editorName(note, me);
  if (who) {
    const name = document.createElement("strong");
    name.className = "who";
    name.textContent = who;
    if (who !== "you") name.title = `@${note.updatedBy.username}`;
    parts.push(" by ", name);
  }
  el.replaceChildren(...parts);
}
