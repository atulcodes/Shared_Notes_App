// The change-email dialog. The new address must be confirmed from its
// inbox; the current email stays in use until then.
import * as api from "/api.js";
import { render, showMessage } from "/dom.js";
import { state } from "/state.js";
import { handleAuthError } from "/views/session.js";

export function openChangeEmail() {
  const r = render("tpl-email");
  document.body.append(r.root);
  r.root.addEventListener("close", () => r.root.remove());
  r.current.textContent = `Your email is ${state.me.email}. We'll send a confirmation link to the new address; your email changes when you open it.`;
  r.form.addEventListener("submit", async (e) => {
    e.preventDefault();
    showMessage(r.error);
    r.submit.disabled = true;
    try {
      const res = await api.account.changeEmail(r.form.elements.email.value, r.form.elements.password.value);
      r.form.hidden = true;
      showMessage(r.notice, res.message);
    } catch (err) {
      if (!handleAuthError(err)) showMessage(r.error, err.message);
    } finally {
      r.submit.disabled = false;
    }
  });
  r.root.showModal();
  r.form.elements.email.focus();
}
