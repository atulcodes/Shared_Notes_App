// Show/hide toggle for password inputs. render() applies it to every
// <input type="password"> in a template, so new password fields get it for free.

let nextId = 0;

export function addPasswordReveal(input) {
  nameFromLabelText(input);
  const wrap = document.createElement("span");
  wrap.className = "pw-field";
  input.replaceWith(wrap);

  const toggle = document.createElement("button");
  toggle.type = "button"; // never submits the form
  toggle.className = "pw-toggle";
  wrap.append(input, toggle);

  const set = (shown) => {
    input.type = shown ? "text" : "password";
    toggle.textContent = shown ? "Hide" : "Show";
    toggle.setAttribute("aria-label", shown ? "Hide password" : "Show password");
    toggle.setAttribute("aria-pressed", String(shown));
  };
  set(false);

  toggle.addEventListener("click", (e) => {
    e.preventDefault(); // inside a <label>: don't re-trigger the input
    const shown = input.type === "password";
    set(shown);
    input.focus();
  });
  // Mask again before submitting so the browser sees (and offers to save) a password.
  input.form?.addEventListener("submit", () => set(false), { capture: true });
}

// The toggle sits inside the input's <label>, so the label's text would become
// "Password Show password". Point the input's name at the label's own text only.
function nameFromLabelText(input) {
  const label = input.closest("label");
  const text = label && [...label.childNodes].find((n) => n.nodeType === Node.TEXT_NODE && n.textContent.trim());
  if (!text) return;
  const span = document.createElement("span");
  span.id = `pw-label-${++nextId}`;
  text.replaceWith(span);
  span.append(text);
  input.setAttribute("aria-labelledby", span.id);
}
