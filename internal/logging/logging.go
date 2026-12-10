// Package logging builds the application's structured logger (log/slog)
// and carries request-scoped attributes (request ID, user ID) in the
// context, so every line logged while serving a request can be correlated.
//
// Levels (see DESIGN.md §9.1):
//   - Debug: detail for diagnosing a problem; off in production by default.
//   - Info:  normal, notable events (startup, requests, sign-ups, shares).
//   - Warn:  something degraded that the app recovered from.
//   - Error: a failure needing attention (5xx, lost DB, mail not sent).
//
// Never log passwords, raw tokens, session cookies or email addresses.
package logging

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"strings"
)

// Config selects the level and output format.
type Config struct {
	Level  string // debug | info | warn | error
	Format string // json | text
}

// New returns a logger writing to w. Records logged with a context carry
// the attributes added to it with With.
func New(w io.Writer, c Config) (*slog.Logger, error) {
	var level slog.Level
	if err := level.UnmarshalText([]byte(strings.ToUpper(c.Level))); err != nil {
		return nil, fmt.Errorf("LOG_LEVEL %q: must be debug, info, warn or error", c.Level)
	}
	opts := &slog.HandlerOptions{Level: level}
	var h slog.Handler
	switch strings.ToLower(c.Format) {
	case "json", "":
		h = slog.NewJSONHandler(w, opts)
	case "text":
		h = slog.NewTextHandler(w, opts)
	default:
		return nil, fmt.Errorf("LOG_FORMAT %q: must be json or text", c.Format)
	}
	return slog.New(contextHandler{h}), nil
}

// Or returns l, or a logger that discards everything when l is nil, so
// services stay usable (for example in tests) without a logger.
func Or(l *slog.Logger) *slog.Logger {
	if l == nil {
		return slog.New(slog.DiscardHandler)
	}
	return l
}

type ctxKey struct{}

// With returns a context whose log records also carry the attributes.
func With(ctx context.Context, attrs ...slog.Attr) context.Context {
	prev, _ := ctx.Value(ctxKey{}).([]slog.Attr)
	return context.WithValue(ctx, ctxKey{}, append(append([]slog.Attr{}, prev...), attrs...))
}

// contextHandler adds the context's attributes to each record.
type contextHandler struct{ slog.Handler }

func (h contextHandler) Handle(ctx context.Context, r slog.Record) error {
	if attrs, ok := ctx.Value(ctxKey{}).([]slog.Attr); ok {
		r.AddAttrs(attrs...)
	}
	return h.Handler.Handle(ctx, r)
}

func (h contextHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return contextHandler{h.Handler.WithAttrs(attrs)}
}

func (h contextHandler) WithGroup(name string) slog.Handler {
	return contextHandler{h.Handler.WithGroup(name)}
}
