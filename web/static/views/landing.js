// The signed-out home page ("#/"): what the app does, with links to
// create an account or sign in. Static content lives in tpl-landing.
import { app, render } from "/dom.js";

export function showLanding() {
  const r = render("tpl-landing");
  app.replaceChildren(r.root);
  window.scrollTo(0, 0);
}
