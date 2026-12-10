// Hash routing. app.js registers the route handler; views call navigate().

let handler = () => {};

export function onNavigate(fn) {
  handler = fn;
  window.addEventListener("hashchange", () => handler());
}

// navigate goes to a hash route, re-running the router even if the hash is
// unchanged (e.g. after signing in on "#/"). `replace` swaps the current
// history entry instead of adding one, for redirects.
export function navigate(hash, { replace = false } = {}) {
  if (location.hash === hash) handler();
  else if (replace) location.replace(hash);
  else location.hash = hash;
}

export const currentHash = () => location.hash.slice(1) || "/";
