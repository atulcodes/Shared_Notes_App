// Client-side state and permissions.

export const state = {
  me: null, // signed-in user from /api/me (with permissions), or null
  notes: [], // sidebar list
  notesLoaded: null, // promise of the first list load, set by the shell
  filter: "", // sidebar search
  shell: null, // refs of the signed-in layout, when shown
};

// Mirrors internal/rbac: gate UI on permissions, never on user type.
export const PERM = { ALL_NOTES: "notes:all", MANAGE_USERS: "users:manage" };
export const USER_TYPES = [["std", "Standard"], ["premium", "Premium"], ["admin", "Admin"]];

export const can = (perm) => !!state.me?.permissions?.includes(perm);
export const typeLabel = (t) => (USER_TYPES.find(([v]) => v === t) || [t, t])[1];
