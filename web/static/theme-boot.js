// Applies the saved theme before the first paint, so a dark-mode user never
// sees a flash of light. A classic (non-module) script in <head>: the CSP
// forbids inline scripts. theme.js owns everything else about the theme.
try {
  const t = localStorage.getItem("theme");
  if (t === "light" || t === "dark") document.documentElement.dataset.theme = t;
} catch { /* storage blocked: follow the system */ }
