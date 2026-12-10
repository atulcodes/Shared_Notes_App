package api

import (
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/atulcodes/Shared_Notes_App/internal/apperr"
)

// statusFor maps application error kinds to HTTP status codes.
var statusFor = map[apperr.Kind]int{
	apperr.Invalid:         http.StatusBadRequest,
	apperr.Unauthorized:    http.StatusUnauthorized,
	apperr.Forbidden:       http.StatusForbidden,
	apperr.NotFound:        http.StatusNotFound,
	apperr.Conflict:        http.StatusConflict,
	apperr.TooManyRequests: http.StatusTooManyRequests,
}

// fail writes err: application errors with their message and status, any
// other error as a logged 500 that reveals nothing.
// Expected rejections (bad input, no access…) are logged at Debug; the
// access log already records their status.
func (s *Server) fail(w http.ResponseWriter, r *http.Request, err error) {
	if e, ok := apperr.As(err); ok {
		if code, known := statusFor[e.Kind]; known {
			s.Log.DebugContext(r.Context(), "request rejected", "status", code, "reason", e.Msg)
			writeJSON(w, code, errorBody{Error: e.Msg, Code: e.Code})
			return
		}
	}
	s.Log.ErrorContext(r.Context(), "request failed", "method", r.Method, "path", r.URL.Path, "err", err)
	writeErr(w, http.StatusInternalServerError, "something went wrong")
}

// errorBody is every error response: a message for people and, for some
// errors, a stable code for the client (e.g. "not_activated").
type errorBody struct {
	Error string `json:"error"`
	Code  string `json:"code,omitempty"`
}

func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON body")
		return false
	}
	return true
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, errorBody{Error: msg})
}

// pathUserID parses the {userID} path parameter.
func pathUserID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("userID"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "bad user id")
		return 0, false
	}
	return id, true
}
