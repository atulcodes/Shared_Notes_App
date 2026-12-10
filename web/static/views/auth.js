// Signed-out screens: sign in, register, activate (verify), forgot and
// reset password. Each mode is data: add a screen by adding an entry to
// AUTH_MODES. Optional hooks: done(res) shows a message instead of signing
// in; oneShot hides the form after success; onError(err, r) handles
// specific errors; usernameCheck shows live username availability.
import * as api from "/api.js";
import { app, render, showMessage } from "/dom.js";
import { navigate } from "/router.js";
import { state } from "/state.js";
import { attachUsernameCheck } from "/views/username-check.js";

const value = (form, name) => form.elements[name].value;

export const AUTH_MODES = {
  login: {
    heading: "Welcome back", sub: "Sign in with your username.",
    fields: ["username", "password"], submit: "Sign in", forgot: true,
    switchText: "New here?", switchLabel: "Create an account", switchTo: "register",
    send: (f) => api.account.login(value(f, "username"), value(f, "password")),
    // An account that isn't activated yet: offer a new activation link.
    onError: (err, r) => {
      r.resend.hidden = err.code !== "not_activated";
    },
  },
  register: {
    heading: "Create your account", sub: "Write notes, share them, edit together.",
    fields: ["username", "name", "email", "password"], submit: "Create account", newPassword: true, emailHint: true,
    usernameCheck: true,
    switchText: "Already have an account?", switchLabel: "Sign in", switchTo: "login",
    send: (f) => api.account.register({
      username: value(f, "username"), name: value(f, "name"), email: value(f, "email"), password: value(f, "password"),
    }),
    done: (res) => res.message, // "check your inbox": no session until activated
    oneShot: true,
    // Someone registered the name since it was checked: show alternatives.
    onError: (err, r) => {
      if (err.status !== 409) return;
      r.usernameCheck?.recheck();
      r.form.elements.username.focus();
    },
  },
  forgot: {
    heading: "Forgot your password?",
    sub: "Enter your account's email. We'll send a link to set a new password, and remind you of your username.",
    fields: ["email"], submit: "Send reset link",
    switchText: "Remembered it?", switchLabel: "Sign in", switchTo: "login",
    send: (f) => api.account.forgotPassword(value(f, "email")),
    done: (res) => res.message, // stay on the page and show this
  },
  reset: {
    heading: "Choose a new password", sub: "You'll be signed out on all other devices.",
    fields: ["password"], submit: "Set password and sign in", newPassword: true, needsToken: true,
    switchText: "", switchLabel: "Back to sign in", switchTo: "login",
    send: (f, token) => api.account.resetPassword(token, value(f, "password")),
  },
  verify: {
    heading: "Confirm your email", sub: "Checking the link from your email…",
    fields: [], submit: "Confirm email", needsToken: true, autoSubmit: true, oneShot: true,
    switchText: "", switchLabel: "Continue to Shared Notes", switchTo: "",
    send: (f, token) => api.account.verifyEmail(token),
    done: (res) => {
      state.me = null; // refetch: email (and maybe permissions) changed
      return res.message;
    },
  },
};

export function showAuth(mode, token = "") {
  const cfg = AUTH_MODES[mode];
  const r = render("tpl-auth");
  r.heading.textContent = cfg.heading;
  r.sub.textContent = cfg.sub;
  for (const f of ["username", "name", "email", "password"]) r[`${f}Row`].hidden = !cfg.fields.includes(f);
  r.emailHint.hidden = !cfg.emailHint;
  if (cfg.usernameCheck) r.usernameCheck = attachUsernameCheck(r);
  r.forgotLink.hidden = !cfg.forgot;
  r.form.elements.password.autocomplete = cfg.newPassword ? "new-password" : "current-password";
  r.submit.textContent = cfg.submit;
  r.switchText.textContent = cfg.switchText;
  r.switchLink.textContent = cfg.switchLabel;
  r.switchLink.href = `#/${cfg.switchTo}`;

  r.resend.addEventListener("click", async () => {
    r.resend.disabled = true;
    showMessage(r.error);
    try {
      const res = await api.account.resendActivation(value(r.form, "username"), value(r.form, "password"));
      r.resend.hidden = true;
      showMessage(r.notice, res.message);
    } catch (err) {
      showMessage(r.error, err.message);
    } finally {
      r.resend.disabled = false;
    }
  });

  if (cfg.needsToken && !token) {
    showMessage(r.error, "This link is incomplete. Request a new one.");
    r.submit.disabled = true;
  }

  r.form.addEventListener("submit", async (e) => {
    e.preventDefault();
    showMessage(r.error);
    showMessage(r.notice);
    r.resend.hidden = true;
    r.submit.disabled = true;
    try {
      const res = await cfg.send(r.form, token);
      if (cfg.done) {
        showMessage(r.notice, cfg.done(res));
        if (cfg.oneShot) {
          r.submit.hidden = r.forgotLink.hidden = r.emailHint.hidden = r.usernameStatus.hidden = true;
          for (const f of cfg.fields) r[`${f}Row`].hidden = true;
        }
        return;
      }
      state.me = res;
      navigate("#/");
    } catch (err) {
      cfg.onError?.(err, r);
      showMessage(r.error, err.message);
    } finally {
      r.submit.disabled = false;
    }
  });
  app.replaceChildren(r.root);
  if (cfg.fields.length) r.form.elements[cfg.fields[0]].focus();
  if (cfg.autoSubmit && !r.submit.disabled) r.form.requestSubmit();
}
