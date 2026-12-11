// The home page: what the app does. Signed out ("#/" or "#/home") it links
// to creating an account or signing in; signed in ("#/home", from the
// sidebar logo) it offers "Open my notes" and "Sign out" instead. Static
// content lives in tpl-landing; items marked only-in / only-out are shown
// by the signed-in class.
import { app, render } from "/dom.js";
import { state } from "/state.js";
import { signOut } from "/views/session.js";

export function showLanding() {
  const r = render("tpl-landing");
  const me = state.me;
  r.root.classList.toggle("signed-in", !!me);
  if (me) r.meName.textContent = me.name || `@${me.username}`;
  r.root.querySelectorAll("[data-action=sign-out]").forEach((b) => b.addEventListener("click", signOut));
  app.replaceChildren(r.root);
  window.scrollTo(0, 0);
}
