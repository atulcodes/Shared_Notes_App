// Browser logging. Levels match the server's: debug, info, warn, error.
// Debug and info are hidden by default. Turn them on in the console with
// localStorage.setItem("log", "debug") and reload; set "warn" or "error"
// to see less. Never log passwords, tokens or note contents.

const LEVELS = { debug: 10, info: 20, warn: 30, error: 40 };

function threshold() {
  try {
    return LEVELS[localStorage.getItem("log")] ?? LEVELS.warn;
  } catch {
    return LEVELS.warn; // storage blocked (e.g. privacy mode)
  }
}

const min = threshold();

function emit(level, msg, data) {
  if (LEVELS[level] < min) return;
  const args = [`[notes] ${msg}`];
  if (data !== undefined) args.push(data);
  console[level](...args);
}

export const log = {
  debug: (msg, data) => emit("debug", msg, data),
  info: (msg, data) => emit("info", msg, data),
  warn: (msg, data) => emit("warn", msg, data),
  error: (msg, data) => emit("error", msg, data),
};

// Anything thrown and not handled ends up here, with what is needed to
// match it to server logs.
window.addEventListener("error", (e) => log.error("uncaught error", e.error || e.message));
window.addEventListener("unhandledrejection", (e) => log.error("unhandled promise rejection", e.reason));
