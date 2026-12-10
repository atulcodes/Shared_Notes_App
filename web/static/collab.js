// Real-time sync of one note over WebSocket using a Yjs CRDT.
// Protocol (see internal/collab/hub.go):
//   binary server->client: [type][seq u64 BE][payload]  type 1=snapshot 2=update 3=ack
//   binary client->server: [2][yjs update]
//   text  server->client:  {"type":"synced","seq","canEdit"} | {"type":"presence","users":[...]}
//                          | {"type":"access","canEdit"} (the owner changed this user's access)
//   text  client->server:  {"type":"snapshot","seq","title","preview","state":base64}
// View-only clients never send updates or snapshots (the server refuses them).
import * as Y from "/vendor/yjs.mjs";
import { log } from "/log.js";

const MSG_SNAPSHOT = 1, MSG_UPDATE = 2, MSG_ACK = 3;
const REMOTE = "remote", LOCAL = "local";
const FLUSH_MS = 60;          // batch keystrokes into one update
const SNAPSHOT_IDLE_MS = 2500; // compact after this much quiet
const NO_RETRY = new Set([4003, 4009]);
const PREVIEW_CHARS = 200; // the server keeps only this much text, for note lists

export class NoteSession {
  // onEdited(user) reports each live edit: user is null for your own
  // edits here, else the {id, name, username} who made the remote one.
  constructor(noteId, { canEdit = true, onStatus, onPresence, onSynced, onFatal, onAccess, onEdited }) {
    this.noteId = noteId;
    this.canEdit = canEdit;
    this.cb = { onStatus, onPresence, onSynced, onFatal, onAccess, onEdited };
    this.remoteEditor = null; // who the server says made the remote updates now arriving
    this.doc = new Y.Doc();
    this.title = this.doc.getText("title");
    this.body = this.doc.getText("body");
    this.undo = new Y.UndoManager([this.title, this.body], { trackedOrigins: new Set([LOCAL]), captureTimeout: 400 });

    this.seenSeq = 0;          // every update with seq <= seenSeq is in this.doc
    this.snapshotSeq = 0;      // last seq we compacted at
    this.queue = [];           // local updates not yet sent
    this.inflight = 0;         // sent, not yet acked
    this.dirtySinceSnapshot = false;
    this.everSynced = false;
    this.closed = false;
    this.retry = 0;

    this.doc.on("update", (update, origin) => {
      if (origin === REMOTE) return;
      if (!this.canEdit) return log.warn("local change while view-only; not sent", { note: this.noteId });
      this.queue.push(update);
      this.dirtySinceSnapshot = true;
      this.cb.onEdited?.(null);
      this.scheduleFlush();
      this.status();
    });
    this.onUnload = () => this.flush();
    window.addEventListener("pagehide", this.onUnload);
    this.connect();
  }

  connect() {
    if (this.closed) return;
    const proto = location.protocol === "https:" ? "wss" : "ws";
    const ws = new WebSocket(`${proto}://${location.host}/api/notes/${this.noteId}/ws`);
    ws.binaryType = "arraybuffer";
    this.ws = ws;
    this.synced = false;
    this.inflight = 0;
    // Mirror of what the server holds, used once to work out which local
    // edits it is missing (edits made offline or lost on a dropped socket).
    this.serverDoc = new Y.Doc();
    this.status();

    log.debug("connecting", { note: this.noteId });
    ws.onmessage = (ev) => (typeof ev.data === "string" ? this.onText(JSON.parse(ev.data)) : this.onBinary(new Uint8Array(ev.data)));
    ws.onclose = (ev) => {
      if (this.ws !== ws) return;
      this.synced = false;
      if (this.closed) return;
      if (NO_RETRY.has(ev.code)) {
        log.info("closed by server", { note: this.noteId, code: ev.code, reason: ev.reason });
        this.closed = true;
        this.cb.onFatal?.(ev.reason || "Disconnected");
        return;
      }
      this.status();
      const delay = Math.min(10000, 500 * 2 ** this.retry++) * (0.75 + Math.random() / 2);
      log.info("connection lost; reconnecting", { note: this.noteId, code: ev.code, inMs: Math.round(delay) });
      this.reconnectTimer = setTimeout(() => this.connect(), delay);
    };
  }

  onBinary(buf) {
    const type = buf[0];
    const seq = Number(new DataView(buf.buffer, buf.byteOffset + 1, 8).getBigUint64(0));
    const payload = buf.subarray(9);
    if (type === MSG_SNAPSHOT || type === MSG_UPDATE) {
      Y.applyUpdate(this.doc, payload, REMOTE);
      if (this.serverDoc) Y.applyUpdate(this.serverDoc, payload, REMOTE);
      // Live edits only: the backlog sent while (re)connecting is history.
      if (type === MSG_UPDATE && this.synced) this.cb.onEdited?.(this.remoteEditor);
    } else if (type === MSG_ACK) {
      this.inflight = Math.max(0, this.inflight - 1);
      if (this.inflight === 0) this.scheduleSnapshot();
    }
    if (seq > this.seenSeq) this.seenSeq = seq;
    this.status();
  }

  onText(msg) {
    if (msg.type === "synced") {
      this.retry = 0;
      if (typeof msg.canEdit === "boolean") this.setCanEdit(msg.canEdit);
      log.debug("synced", { note: this.noteId, seq: msg.seq, canEdit: this.canEdit });
      if (msg.seq > this.seenSeq) this.seenSeq = msg.seq;
      // Send everything we have that the server lacks; this supersedes the
      // queue. Only when something really is missing: encodeStateAsUpdate
      // always carries the whole delete set (state vectors don't track
      // deletions), so for any note that ever had text deleted it is never
      // empty, and sending it would save the note just for being opened.
      // Snapshots compare inserts and deletions both.
      const differs = !Y.equalSnapshots(Y.snapshot(this.doc), Y.snapshot(this.serverDoc));
      const missing = differs ? Y.encodeStateAsUpdate(this.doc, Y.encodeStateVector(this.serverDoc)) : null;
      this.serverDoc.destroy();
      this.serverDoc = null;
      this.queue = this.canEdit && missing ? [missing] : [];
      if (missing) log.info("sending edits the server missed", { note: this.noteId, bytes: missing.length });
      this.synced = true;
      this.flush();
      if (!this.everSynced) {
        this.everSynced = true;
        this.cb.onSynced?.();
      }
      this.status();
    } else if (msg.type === "edited") {
      this.remoteEditor = msg.user;
    } else if (msg.type === "presence") {
      this.cb.onPresence?.(msg.users);
    } else if (msg.type === "access") {
      log.info("access changed", { note: this.noteId, canEdit: msg.canEdit });
      this.setCanEdit(msg.canEdit);
      this.status();
    }
  }

  setCanEdit(canEdit) {
    if (canEdit === this.canEdit) return;
    this.canEdit = canEdit;
    if (!canEdit) this.queue = [];
    this.cb.onAccess?.(canEdit);
  }

  scheduleFlush() {
    if (!this.flushTimer) this.flushTimer = setTimeout(() => this.flush(), FLUSH_MS);
  }

  flush() {
    clearTimeout(this.flushTimer);
    this.flushTimer = null;
    if (!this.synced || this.ws.readyState !== WebSocket.OPEN || this.queue.length === 0) return;
    const update = this.queue.length === 1 ? this.queue[0] : Y.mergeUpdates(this.queue);
    this.queue = [];
    const frame = new Uint8Array(update.length + 1);
    frame[0] = MSG_UPDATE;
    frame.set(update, 1);
    this.ws.send(frame);
    this.inflight++;
    this.status();
  }

  // Ask the server to fold history into one compact state once editing pauses.
  scheduleSnapshot() {
    clearTimeout(this.snapshotTimer);
    this.snapshotTimer = setTimeout(() => this.sendSnapshot(), SNAPSHOT_IDLE_MS);
  }

  sendSnapshot() {
    if (!this.canEdit || !this.synced || !this.dirtySinceSnapshot || this.inflight > 0 || this.queue.length > 0) return;
    // The server may already be closing the socket (e.g. the note was just
    // deleted); sending then fails and only logs an error in the browser.
    if (this.ws?.readyState !== WebSocket.OPEN) return;
    if (this.seenSeq <= this.snapshotSeq) return;
    const state = Y.encodeStateAsUpdate(this.doc);
    this.ws.send(JSON.stringify({
      type: "snapshot",
      seq: this.seenSeq,
      title: this.title.toString(),
      preview: this.body.toString().slice(0, PREVIEW_CHARS),
      state: toBase64(state),
    }));
    this.snapshotSeq = this.seenSeq;
    this.dirtySinceSnapshot = false;
  }

  status() {
    let s;
    if (!this.ws || this.ws.readyState !== WebSocket.OPEN || !this.synced) {
      s = this.everSynced ? (this.queue.length ? "Offline · changes kept on this device" : "Reconnecting…") : "Connecting…";
    } else if (!this.canEdit) s = "View only";
    else if (this.queue.length || this.inflight) s = "Saving…";
    else s = "Saved";
    if (s !== this.lastStatus) {
      this.lastStatus = s;
      this.cb.onStatus?.(s);
    }
  }

  close() {
    this.flush();
    this.sendSnapshot();
    this.closed = true;
    clearTimeout(this.reconnectTimer);
    clearTimeout(this.snapshotTimer);
    window.removeEventListener("pagehide", this.onUnload);
    this.ws?.close(1000);
    this.undo.destroy();
    this.doc.destroy();
  }
}

// Two-way binding between a Y.Text and an <input>/<textarea>, keeping the
// caret in place when remote edits arrive.
export function bindText(ytext, el, undo) {
  let composing = false;
  el.value = ytext.toString();

  const pushLocal = () => {
    const prev = ytext.toString(), next = el.value;
    if (prev === next) return;
    let start = 0;
    const min = Math.min(prev.length, next.length);
    while (start < min && prev[start] === next[start]) start++;
    let end = 0;
    while (end < min - start && prev[prev.length - 1 - end] === next[next.length - 1 - end]) end++;
    ytext.doc.transact(() => {
      if (prev.length - start - end > 0) ytext.delete(start, prev.length - start - end);
      const ins = next.slice(start, next.length - end);
      if (ins) ytext.insert(start, ins);
    }, LOCAL);
  };

  const onInput = () => { if (!composing) pushLocal(); };
  const onCompStart = () => { composing = true; };
  const onCompEnd = () => { composing = false; pushLocal(); };
  const onKey = (e) => {
    if (el.readOnly || !(e.metaKey || e.ctrlKey) || e.key.toLowerCase() !== "z") return;
    e.preventDefault();
    e.shiftKey ? undo.redo() : undo.undo();
  };

  const observer = (event) => {
    if (event.transaction.origin === LOCAL) return; // the element already shows it
    let { selectionStart: s, selectionEnd: e } = el;
    let pos = 0;
    for (const op of event.delta) {
      if (op.retain) pos += op.retain;
      else if (op.insert) {
        const n = op.insert.length;
        if (pos <= s) s += n;
        if (pos < e) e += n;
        pos += n;
      } else if (op.delete) {
        const n = op.delete;
        if (pos < s) s -= Math.min(n, s - pos);
        if (pos < e) e -= Math.min(n, e - pos);
      }
    }
    if (e < s) e = s;
    el.value = ytext.toString();
    if (document.activeElement === el) el.setSelectionRange(s, e);
  };

  el.addEventListener("input", onInput);
  el.addEventListener("compositionstart", onCompStart);
  el.addEventListener("compositionend", onCompEnd);
  el.addEventListener("keydown", onKey);
  ytext.observe(observer);
  return () => {
    el.removeEventListener("input", onInput);
    el.removeEventListener("compositionstart", onCompStart);
    el.removeEventListener("compositionend", onCompEnd);
    el.removeEventListener("keydown", onKey);
    ytext.unobserve(observer);
  };
}

function toBase64(bytes) {
  let s = "";
  for (let i = 0; i < bytes.length; i += 0x8000) s += String.fromCharCode.apply(null, bytes.subarray(i, i + 0x8000));
  return btoa(s);
}
