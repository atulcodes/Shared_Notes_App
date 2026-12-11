// Signing out, whether chosen or because the session expired.
import * as api from "/api.js";
import { closeOpenNote } from "/live.js";
import { navigate } from "/router.js";
import { state } from "/state.js";

function clear() {
  closeOpenNote();
  state.me = null;
  state.shell = null;
  state.notes = [];
}

// signedOut handles a 401: the session is gone, so show sign-in.
export function signedOut() {
  clear();
  navigate("#/login");
}

// signOut is the user's choice: end the session and go to the home page.
export async function signOut() {
  closeOpenNote();
  await api.account.logout().catch(() => {});
  clear();
  navigate("#/");
}

// handleAuthError signs out on 401 and reports whether it did.
export function handleAuthError(err) {
  if (err?.status !== 401) return false;
  signedOut();
  return true;
}
