// Human-friendly times, in the reader's own locale and time zone:
// "just now", "5 min ago", "today at 2:05 pm", "yesterday at 9:12 am",
// "Monday at 9:12 am", "3 Dec", "3 Dec 2025". fullTime gives the exact
// moment, for tooltips: "10 Dec 2026 at 2:05 pm". Clock times are always
// 12-hour with a lowercase am/pm, whatever the browser's locale prefers.

const MIN = 60 * 1000;
const DAY = 24 * 60 * MIN;

function clock(d) {
  const h = d.getHours();
  return `${h % 12 || 12}:${String(d.getMinutes()).padStart(2, "0")} ${h < 12 ? "am" : "pm"}`;
}
const startOfDay = (d) => new Date(d.getFullYear(), d.getMonth(), d.getDate()).getTime();

export function friendlyTime(when, now = new Date()) {
  const d = new Date(when);
  if (Number.isNaN(d.getTime())) return "";
  const ago = now - d;
  if (ago < 45 * 1000) return "just now"; // also absorbs small clock skew
  if (ago < 60 * MIN) return `${Math.round(ago / MIN)} min ago`;
  const days = Math.round((startOfDay(now) - startOfDay(d)) / DAY);
  if (days === 0) return `today at ${clock(d)}`;
  if (days === 1) return `yesterday at ${clock(d)}`;
  if (days < 7) return `${d.toLocaleDateString([], { weekday: "long" })} at ${clock(d)}`;
  const sameYear = d.getFullYear() === now.getFullYear();
  return d.toLocaleDateString([], { day: "numeric", month: "short", ...(sameYear ? {} : { year: "numeric" }) });
}

export function fullTime(when) {
  const d = new Date(when);
  return Number.isNaN(d.getTime()) ? "" : `${d.toLocaleDateString([], { dateStyle: "medium" })} at ${clock(d)}`;
}
