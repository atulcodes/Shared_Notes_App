// HTTP client for the JSON API. Every endpoint URL lives here, so views
// depend on intent (notes.share) rather than on routes and fetch details.

export class ApiError extends Error {
  constructor(message, status) {
    super(message);
    this.status = status;
  }
}

async function request(method, path, body) {
  const res = await fetch(path, {
    method,
    headers: body ? { "Content-Type": "application/json" } : {},
    body: body ? JSON.stringify(body) : undefined,
    credentials: "same-origin",
  });
  if (res.status === 204) return null;
  const data = await res.json().catch(() => ({}));
  if (!res.ok) throw new ApiError(data.error || `Request failed (${res.status})`, res.status);
  return data;
}

const q = (s) => encodeURIComponent(s.trim());

export const account = {
  me: () => request("GET", "/api/me"),
  login: (username, password) => request("POST", "/api/auth/login", { username, password }),
  register: (fields) => request("POST", "/api/auth/register", fields),
  logout: () => request("POST", "/api/auth/logout", {}),
  forgotPassword: (email) => request("POST", "/api/auth/forgot", { email }),
  resetPassword: (token, password) => request("POST", "/api/auth/reset", { token, password }),
  verifyEmail: (token) => request("POST", "/api/auth/verify-email", { token }),
  resendVerification: () => request("POST", "/api/me/email/verification", {}),
  changeEmail: (email, password) => request("PUT", "/api/me/email", { email, password }),
};

export const notes = {
  list: () => request("GET", "/api/notes"),
  create: () => request("POST", "/api/notes", {}),
  get: (id) => request("GET", `/api/notes/${id}`),
  remove: (id) => request("DELETE", `/api/notes/${id}`),
  collaborators: (id) => request("GET", `/api/notes/${id}/collaborators`),
  share: (id, username) => request("POST", `/api/notes/${id}/collaborators`, { username }),
  unshare: (id, userId) => request("DELETE", `/api/notes/${id}/collaborators/${userId}`),
};

export const admin = {
  users: (search) => request("GET", `/api/admin/users?q=${q(search)}`),
  notes: (search) => request("GET", `/api/admin/notes?q=${q(search)}`),
  setUserType: (userId, userType) => request("PATCH", `/api/admin/users/${userId}`, { userType }),
  deleteUser: (userId) => request("DELETE", `/api/admin/users/${userId}`),
};
