// Email verification prompt (in the sidebar) and the change-email dialog.
import * as api from "/api.js";
import { render, showMessage } from "/dom.js";
import { state } from "/state.js";
import { handleAuthError } from "/views/session.js";

// showVerifyBar prompts users with an unverified email to verify it.
export function showVerifyBar(shell) {
  const verified = state.me.emailVerified;
  shell.verifyBar.hidden = verified;
  if (verified) return;
  shell.verifyEmail.textContent = shell.verifyEmail.title = state.me.email;
  const say = (msg) => showMessage(shell.verifyMsg, msg);
  shell.resend.onclick = async () => {
    shell.resend.disabled = true;
    try {
      say((await api.account.resendVerification()).message);
    } catch (err) {
      if (!handleAuthError(err)) say(err.message);
    } finally {
      shell.resend.disabled = false;
    }
  };
  shell.changeEmail.onclick = () => openChangeEmail((me) => {
    state.me = { ...state.me, ...me };
    showVerifyBar(shell);
    say(me.emailVerified ? "" : `We sent a verification link to ${me.email}.`);
  });
}

function openChangeEmail(onChanged) {
  const r = render("tpl-email");
  document.body.append(r.root);
  r.root.addEventListener("close", () => r.root.remove());
  r.form.elements.email.value = state.me.email;
  r.form.addEventListener("submit", async (e) => {
    e.preventDefault();
    showMessage(r.error);
    r.submit.disabled = true;
    try {
      const me = await api.account.changeEmail(r.form.elements.email.value, r.form.elements.password.value);
      r.root.close();
      onChanged(me);
    } catch (err) {
      if (!handleAuthError(err)) showMessage(r.error, err.message);
    } finally {
      r.submit.disabled = false;
    }
  });
  r.root.showModal();
  r.form.elements.email.select();
}
