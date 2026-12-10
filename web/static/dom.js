// Small DOM helpers shared by the views.
import { addPasswordReveal } from "/password-reveal.js";
import { themeButton } from "/views/theme-switch.js";

// render clones a <template> and collects its [data-ref] elements.
export function render(tplId) {
  const node = document.getElementById(tplId).content.firstElementChild.cloneNode(true);
  const refs = { root: node };
  node.querySelectorAll("[data-ref]").forEach((e) => (refs[e.dataset.ref] = e));
  node.querySelectorAll('input[type="password"]').forEach(addPasswordReveal);
  node.querySelectorAll("[data-ref=themeSlot]").forEach((slot) => slot.replaceWith(themeButton()));
  return refs;
}

export function el(tag, cls, text) {
  const e = document.createElement(tag);
  if (cls) e.className = cls;
  if (text != null) e.textContent = text;
  return e;
}

export function button(label, cls, onClick) {
  const b = el("button", `btn small ${cls}`, label);
  b.addEventListener("click", onClick);
  return b;
}

// showMessage puts text in an element and hides it when empty.
export function showMessage(target, msg) {
  target.textContent = msg || "";
  target.hidden = !msg;
}

const initials = (n) => n.split(/\s+/).filter(Boolean).slice(0, 2).map((w) => w[0].toUpperCase()).join("") || "?";

export function avatar(name, id) {
  const a = el("span", `avatar c${Math.abs(Number(id) || 0) % 6}`, initials(name));
  a.title = name;
  return a;
}

export function timeAgo(iso) {
  const s = (Date.now() - new Date(iso)) / 1000;
  if (s < 60) return "just now";
  if (s < 3600) return `${Math.floor(s / 60)}m ago`;
  if (s < 86400) return `${Math.floor(s / 3600)}h ago`;
  return new Date(iso).toLocaleDateString(undefined, { month: "short", day: "numeric" });
}

export const app = document.getElementById("app");
