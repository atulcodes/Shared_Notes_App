// Drag the sidebar's right edge to resize it. Also works from the keyboard
// (focus the handle, then ←/→, Shift for bigger steps, Home/End), and a
// double-click resets it. The width is remembered per browser.
//
// The width is applied as the --sidebar-w custom property through the
// CSSOM (style.setProperty), which the CSP allows; style="" markup is not.
import { log } from "/log.js";

const KEY = "sidebarWidth";
export const SIDEBAR = { min: 200, default: 280, max: 520 };
const STEP = 16;

// The widest the sidebar may be: SIDEBAR.max, but always leaving at least
// half the window to the note.
const maxWidth = () => Math.max(SIDEBAR.min, Math.min(SIDEBAR.max, Math.floor(window.innerWidth / 2)));
const clamp = (w) => Math.round(Math.min(maxWidth(), Math.max(SIDEBAR.min, w)));

function saved() {
  try {
    const w = Number(localStorage.getItem(KEY));
    return Number.isFinite(w) && w > 0 ? w : SIDEBAR.default;
  } catch {
    return SIDEBAR.default;
  }
}

function save(w) {
  try {
    if (w === SIDEBAR.default) localStorage.removeItem(KEY);
    else localStorage.setItem(KEY, String(w));
  } catch { /* storage blocked: this page only */ }
}

// makeSidebarResizable wires r.resizer (the handle) to set the width of
// r.root (the shell grid).
export function makeSidebarResizable(r) {
  const shell = r.root;
  const handle = r.resizer;
  let width = SIDEBAR.default;

  const apply = (w) => {
    width = clamp(w);
    shell.style.setProperty("--sidebar-w", `${width}px`);
    handle.setAttribute("aria-valuenow", String(width));
    handle.setAttribute("aria-valuemax", String(maxWidth()));
  };
  const commit = () => {
    save(width);
    log.debug("sidebar resized", { width });
  };

  handle.setAttribute("aria-valuemin", String(SIDEBAR.min));
  apply(saved());

  handle.addEventListener("pointerdown", (e) => {
    if (e.button !== 0) return;
    e.preventDefault();
    handle.setPointerCapture(e.pointerId);
    const startX = e.clientX;
    const startW = width;
    document.body.classList.add("resizing");
    const move = (ev) => apply(startW + ev.clientX - startX);
    const end = () => {
      handle.removeEventListener("pointermove", move);
      document.body.classList.remove("resizing");
      commit();
    };
    handle.addEventListener("pointermove", move);
    handle.addEventListener("pointerup", end, { once: true });
    handle.addEventListener("pointercancel", end, { once: true });
  });

  handle.addEventListener("dblclick", () => {
    apply(SIDEBAR.default);
    commit();
  });

  handle.addEventListener("keydown", (e) => {
    const step = e.shiftKey ? STEP * 3 : STEP;
    const to = { ArrowLeft: width - step, ArrowRight: width + step, Home: SIDEBAR.min, End: maxWidth() }[e.key];
    if (to === undefined) return;
    e.preventDefault();
    apply(to);
    commit();
  });

  // A smaller window may no longer have room for the saved width.
  const onResize = () => {
    if (!shell.isConnected) return window.removeEventListener("resize", onResize);
    apply(saved());
  };
  window.addEventListener("resize", onResize);
}
