// Package audit records privileged and destructive actions.
package audit

import (
	"log/slog"

	"github.com/atulcodes/Shared_Notes_App/internal/store"
)

// Logger writes audit records to the structured log as msg=audit.
type Logger struct{ Log *slog.Logger }

// Record logs who did what; kv are extra key/value pairs (e.g. "note", id).
func (l Logger) Record(actor store.User, action string, kv ...any) {
	args := append([]any{"actor_id", actor.ID, "actor_username", actor.Username, "actor_type", actor.Type, "action", action}, kv...)
	l.Log.Info("audit", args...)
}
