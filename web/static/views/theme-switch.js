// The theme button: one click moves System → Light → Dark → System. Its
// icon and label always say what is in use and what a click will do.
// (It builds its own elements rather than using dom.js, which imports it.)
import { THEMES, currentTheme, setTheme } from "/theme.js";

const LABEL = { system: "System", light: "Light", dark: "Dark" };

// 24×24 stroke icons: font glyphs for these render inconsistently.
const ICON = {
  system: ["M3 5h18v11H3z", "M8 20h8", "M12 16v4"], // a screen
  light: [ // a sun
    "M12 8a4 4 0 1 0 0 8a4 4 0 1 0 0-8", "M12 2v2", "M12 20v2", "M2 12h2", "M20 12h2",
    "M4.9 4.9l1.4 1.4", "M17.7 17.7l1.4 1.4", "M4.9 19.1l1.4-1.4", "M17.7 6.3l1.4-1.4",
  ],
  dark: ["M20 14.5A8 8 0 0 1 9.5 4a8 8 0 1 0 10.5 10.5z"], // a moon
};
const SVG_NS = "http://www.w3.org/2000/svg";
const SVG_ATTRS = {
  viewBox: "0 0 24 24", width: "16", height: "16", fill: "none", stroke: "currentColor",
  "stroke-width": "2", "stroke-linecap": "round", "stroke-linejoin": "round", "aria-hidden": "true",
};

function icon(paths) {
  const svg = document.createElementNS(SVG_NS, "svg");
  for (const [k, v] of Object.entries(SVG_ATTRS)) svg.setAttribute(k, v);
  for (const d of paths) {
    const path = document.createElementNS(SVG_NS, "path");
    path.setAttribute("d", d);
    svg.append(path);
  }
  return svg;
}

const next = (t) => THEMES[(THEMES.indexOf(t) + 1) % THEMES.length];

// themeButton returns a button that stays in step with the theme, even
// when another tab changes it.
export function themeButton() {
  const b = document.createElement("button");
  b.className = "btn ghost small theme-toggle";
  b.type = "button";
  let rendered = false;
  const sync = () => {
    if (rendered && !b.isConnected) { // its screen is gone: stop listening
      window.removeEventListener("themechange", sync);
      return;
    }
    rendered = true;
    const t = currentTheme();
    b.replaceChildren(icon(ICON[t]));
    b.dataset.theme = t;
    const tip = `Theme: ${LABEL[t]}. Switch to ${LABEL[next(t)]}`;
    b.title = tip;
    b.setAttribute("aria-label", tip);
  };
  b.addEventListener("click", () => setTheme(next(currentTheme())));
  window.addEventListener("themechange", sync);
  sync();
  return b;
}
