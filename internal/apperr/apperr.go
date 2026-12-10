// Package apperr defines user-facing application errors. Services return
// them; the HTTP layer maps each Kind to a status code in one place.
// Any other error is treated as internal and never shown to users.
package apperr

import "errors"

type Kind int

const (
	Invalid         Kind = iota + 1 // bad input (400)
	Unauthorized                    // not signed in / bad credentials (401)
	Forbidden                       // signed in but not allowed (403)
	NotFound                        // missing, or hidden from this user (404)
	Conflict                        // clashes with existing state (409)
	TooManyRequests                 // retry later (429)
)

// Error is an error whose message is safe to show to users.
type Error struct {
	Kind Kind
	Msg  string
}

func (e *Error) Error() string { return e.Msg }

func New(k Kind, msg string) *Error { return &Error{Kind: k, Msg: msg} }

// As returns the *Error in err's chain, if any.
func As(err error) (*Error, bool) {
	var e *Error
	ok := errors.As(err, &e)
	return e, ok
}

// IsKind reports whether err is an application error of kind k.
func IsKind(err error, k Kind) bool {
	e, ok := As(err)
	return ok && e.Kind == k
}
