// Live username availability on the registration form. As the user types
// (debounced), it asks the server whether the username is valid and free
// and says so beside the field; a taken name comes with free alternatives
// to pick with one click. The server stays the single source of truth for
// the rules, and registering re-checks anyway.
import * as api from "/api.js";
import { el } from "/dom.js";
import { log } from "/log.js";

const DEBOUNCE_MS = 350;
const HINT = "3–32 characters: a–z, 0–9, dots, dashes and underscores";
const ICONS = { ok: "✓", taken: "✕", invalid: "!", checking: "…", idle: "", unknown: "" };

// attachUsernameCheck wires the check to r.form.elements.username and the
// r.usernameStatus line. It returns { recheck } so a failed registration
// (someone took the name meanwhile) can refresh the answer.
export function attachUsernameCheck(r) {
  const input = r.form.elements.username;
  let timer = 0; // a pending debounced check, or 0
  let seq = 0; // only the latest answer is shown, whatever order they arrive in

  input.setAttribute("aria-describedby", r.usernameStatus.id);
  r.usernameStatus.hidden = false;

  function show(state, text, suggestions = []) {
    r.usernameStatus.dataset.state = state;
    input.dataset.check = state;
    input.setAttribute("aria-invalid", String(state === "taken" || state === "invalid"));
    r.usernameIcon.textContent = ICONS[state];
    r.usernameText.textContent = text;
    r.usernameText.title = text; // the line is cut short if it doesn't fit
    r.usernameSuggestions.replaceChildren();
    if (!suggestions.length) return;
    r.usernameSuggestions.append(el("span", "", "Try:"));
    for (const name of suggestions) {
      const chip = el("button", "suggestion", `@${name}`);
      chip.type = "button";
      chip.setAttribute("aria-label", `Use ${name}`);
      chip.addEventListener("click", () => {
        input.value = name;
        input.focus();
        check();
      });
      r.usernameSuggestions.append(chip);
    }
    // One row, never wrapped: drop the chips that don't fit whole (a
    // half-visible chip looks broken), keeping at least one.
    const row = r.usernameSuggestions;
    while (row.scrollWidth > row.clientWidth && row.querySelectorAll(".suggestion").length > 1) {
      row.lastElementChild.remove();
    }
  }

  async function check() {
    clearTimeout(timer);
    timer = 0;
    const typed = input.value.trim();
    const mine = ++seq;
    if (!typed) return show("idle", HINT);
    show("checking", `Checking @${typed.toLowerCase()}…`);
    try {
      const res = await api.account.checkUsername(typed);
      if (mine !== seq) return;
      if (res.available) {
        const note = typed !== res.username ? " (usernames are lowercase)" : "";
        show("ok", `${res.message}${note}`);
      } else {
        show(res.reason === "taken" ? "taken" : "invalid", res.message, res.suggestions || []);
      }
    } catch (err) {
      if (mine !== seq) return;
      log.debug("username check failed", { status: err.status });
      show("unknown", "Couldn't check just now. We'll check when you create the account.");
    }
  }

  input.addEventListener("input", () => {
    clearTimeout(timer);
    timer = 0;
    seq++; // drop any answer still in flight for older text
    if (!input.value.trim()) return show("idle", HINT);
    timer = setTimeout(check, DEBOUNCE_MS);
  });
  input.addEventListener("blur", () => {
    if (timer) check(); // typed and left before the debounce: answer now
  });

  show("idle", HINT);
  return { recheck: check };
}
