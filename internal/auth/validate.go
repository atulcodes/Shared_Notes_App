package auth

import (
	"net/mail"
	"regexp"
	"strings"
	"unicode/utf8"
)

// ValidationError carries a message that is safe to show to the user.
type ValidationError struct{ Msg string }

func (e ValidationError) Error() string { return e.Msg }

var usernameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_.-]{2,31}$`)

// NormalizeUsername trims and lower-cases a username (usernames are case-insensitive).
func NormalizeUsername(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

// NormalizeEmail trims and lower-cases an email address.
func NormalizeEmail(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

// ValidateUsername expects a normalized username.
func ValidateUsername(u string) error {
	if !usernameRe.MatchString(u) {
		return ValidationError{"username must be 3–32 characters: letters, numbers, '.', '_' or '-', starting with a letter or number"}
	}
	return nil
}

// ValidateEmail expects a normalized email.
func ValidateEmail(e string) error {
	if a, err := mail.ParseAddress(e); err != nil || a.Address != e || len(e) > 254 {
		return ValidationError{"enter a valid email address"}
	}
	return nil
}

func ValidatePassword(pw string) error {
	if utf8.RuneCountInString(pw) < 8 || len(pw) > 72 { // bcrypt uses at most 72 bytes
		return ValidationError{"password must be 8–72 characters"}
	}
	return nil
}

func ValidateName(n string) error {
	if n == "" || utf8.RuneCountInString(n) > 80 {
		return ValidationError{"name must be 1–80 characters"}
	}
	return nil
}
