// Entry point: routes hash URLs to views. Each view lives in /views.
import "/log.js"; // first: reports uncaught errors
import * as api from "/api.js";
import { closeOpenNote } from "/live.js";
import { currentHash, onNavigate } from "/router.js";
import { PERM, can, state } from "/state.js";
import { showAdmin } from "/views/admin.js";
import { AUTH_MODES, showAuth } from "/views/auth.js";
import { openNote } from "/views/editor.js";
import { showLanding } from "/views/landing.js";
import { openLatestNote, showShell } from "/views/shell.js";

async function route() {
  const hash = currentHash();
  const [path, query = ""] = hash.split("?");
  const mode = path.slice(1);

  // Links from emails work whether or not this browser is signed in.
  if (AUTH_MODES[mode]?.needsToken) {
    closeOpenNote();
    state.shell = null;
    return showAuth(mode, new URLSearchParams(query).get("token") || "");
  }
  if (!state.me) state.me = await api.account.me().catch(() => null);
  // The home page: always at #/home (the sidebar logo), and at #/ when
  // signed out. Signed in, #/ opens the notes instead.
  if (path === "/home" || (!state.me && path === "/")) {
    closeOpenNote();
    state.shell = null; // "My notes" rebuilds the notes layout
    return showLanding();
  }
  if (!state.me) {
    closeOpenNote();
    state.shell = null;
    return showAuth(AUTH_MODES[mode] ? mode : "login");
  }
  if (AUTH_MODES[mode]) return (location.hash = "#/");

  if (!state.shell) showShell();
  state.shell.adminLink.classList.toggle("active", hash === "/admin");
  const note = hash.match(/^\/n\/([0-9a-f-]{36})$/);
  if (note) openNote(note[1]);
  else if (hash === "/admin" && can(PERM.MANAGE_USERS)) showAdmin();
  else openLatestNote();
}

onNavigate(route);
route();
