// Theme preference: "system" (follow the OS), "light" or "dark", kept in
// localStorage so it applies before sign-in and on the next visit. The
// stylesheet does the rest: colors use light-dark(), which follows
// color-scheme, which [data-theme] pins (see styles.css).
import { log } from "/log.js";

const KEY = "theme";
export const THEMES = ["system", "light", "dark"];

export function currentTheme() {
  const t = document.documentElement.dataset.theme;
  return THEMES.includes(t) ? t : "system";
}

function apply(t) {
  if (t === "system") delete document.documentElement.dataset.theme;
  else document.documentElement.dataset.theme = t;
  window.dispatchEvent(new CustomEvent("themechange", { detail: t }));
}

export function setTheme(t) {
  if (!THEMES.includes(t)) return;
  try {
    if (t === "system") localStorage.removeItem(KEY);
    else localStorage.setItem(KEY, t);
  } catch { /* storage blocked: applies to this page only */ }
  apply(t);
  log.debug("theme set", { theme: t });
}

// Another tab changed the theme: follow it.
window.addEventListener("storage", (e) => {
  if (e.key === KEY || e.key === null) apply(THEMES.includes(e.newValue) ? e.newValue : "system");
});
