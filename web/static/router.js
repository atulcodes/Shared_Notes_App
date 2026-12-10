// Hash routing. app.js registers the route handler; views call navigate().

let handler = () => {};

export function onNavigate(fn) {
  handler = fn;
  window.addEventListener("hashchange", () => handler());
}

// navigate goes to a hash route, re-running the router even if the hash is
// unchanged (e.g. after signing in on "#/").
export function navigate(hash) {
  if (location.hash === hash) handler();
  else location.hash = hash;
}

export const currentHash = () => location.hash.slice(1) || "/";
