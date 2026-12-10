// The editor's save indicator. collab.js reports every state change, which
// while typing flips between "Saving…" and "Saved" several times a second.
// This smooths that for people: after "Saving…", "Saved" appears only once
// saves have stayed done for SETTLE_MS (so continuous typing reads as one
// save) and "Saving…" has been up for at least HOLD_MS. Each label fades in,
// with a dot showing the state at a glance.
import { el } from "/dom.js";

const HOLD_MS = 700;
const SETTLE_MS = 500;

const stateOf = (text) =>
  text === "Saving…" ? "saving"
  : text === "Saved" ? "saved"
  : text === "View only" ? "readonly"
  : /^Offline|^Disconnected/.test(text) ? "offline"
  : "connecting";

// saveStatus takes over `target` and returns set(text).
export function saveStatus(target) {
  const dot = el("span", "status-dot");
  dot.setAttribute("aria-hidden", "true");
  let label = el("span", "status-label");
  target.replaceChildren(dot, label);
  target.setAttribute("role", "status");

  let shown = null;
  let shownAt = 0;
  let timer;

  function show(text) {
    shown = text;
    shownAt = Date.now();
    target.hidden = !text;
    target.dataset.state = stateOf(text);
    const next = el("span", "status-label", text); // a new node replays the fade-in
    label.replaceWith(next);
    label = next;
  }

  return function set(text) {
    clearTimeout(timer);
    if (text === shown) return;
    const wait = shown === "Saving…" && text === "Saved" ? Math.max(SETTLE_MS, HOLD_MS - (Date.now() - shownAt)) : 0;
    if (wait > 0) timer = setTimeout(() => show(text), wait);
    else show(text);
  };
}
