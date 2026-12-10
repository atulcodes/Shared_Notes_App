// HTTP client for the JSON API. Every endpoint URL lives here, so views
// depend on intent (notes.share) rather than on routes and fetch details.
import { log } from "/log.js";

// ApiError carries the server's message, HTTP status, optional machine
// code (e.g. "not_activated") and the request ID that server logs use.
export class ApiError extends Error {
  constructor(message, status, code, requestId) {
    super(message);
    this.status = status;
    this.code = code;
    this.requestId = requestId;
  }
}

async function request(method, path, body) {
  let res;
  try {
    res = await fetch(path, {
      method,
      headers: body ? { "Content-Type": "application/json" } : {},
      body: body ? JSON.stringify(body) : undefined,
      credentials: "same-origin",
    });
  } catch (err) {
    log.warn(`${method} ${path}: network error`, err);
    throw new ApiError("Can't reach the server. Check your connection and try again.", 0);
  }
  const requestId = res.headers.get("X-Request-Id");
  if (res.status === 204) return null;
  const data = await res.json().catch(() => ({}));
  if (!res.ok) {
    const err = new ApiError(data.error || `Request failed (${res.status})`, res.status, data.code, requestId);
    if (res.status >= 500) log.error(`${method} ${path} failed`, { status: res.status, requestId });
    else log.debug(`${method} ${path} rejected`, { status: res.status, code: data.code, requestId });
    throw err;
  }
  log.debug(`${method} ${path}`, { status: res.status, requestId });
  return data;
}

const q = (s) => encodeURIComponent(s.trim());

export const account = {
  me: () => request("GET", "/api/me"),
  login: (username, password) => request("POST", "/api/auth/login", { username, password }),
  checkUsername: (username) => request("GET", `/api/auth/username-availability?username=${q(username)}`),
  register: (fields) => request("POST", "/api/auth/register", fields),
  logout: () => request("POST", "/api/auth/logout", {}),
  forgotPassword: (email) => request("POST", "/api/auth/forgot", { email }),
  resetPassword: (token, password) => request("POST", "/api/auth/reset", { token, password }),
  verifyEmail: (token) => request("POST", "/api/auth/verify-email", { token }),
  resendActivation: (username, password) => request("POST", "/api/auth/activation", { username, password }),
  changeEmail: (email, password) => request("PUT", "/api/me/email", { email, password }),
};

export const notes = {
  list: () => request("GET", "/api/notes"),
  create: () => request("POST", "/api/notes", {}),
  get: (id) => request("GET", `/api/notes/${id}`),
  remove: (id) => request("DELETE", `/api/notes/${id}`),
  collaborators: (id) => request("GET", `/api/notes/${id}/collaborators`),
  share: (id, username, role) => request("POST", `/api/notes/${id}/collaborators`, { username, role }),
  setRole: (id, userId, role) => request("PATCH", `/api/notes/${id}/collaborators/${userId}`, { role }),
  unshare: (id, userId) => request("DELETE", `/api/notes/${id}/collaborators/${userId}`),
};

export const admin = {
  users: (search) => request("GET", `/api/admin/users?q=${q(search)}`),
  notes: (search) => request("GET", `/api/admin/notes?q=${q(search)}`),
  setUserType: (userId, userType) => request("PATCH", `/api/admin/users/${userId}`, { userType }),
  deleteUser: (userId) => request("DELETE", `/api/admin/users/${userId}`),
};
