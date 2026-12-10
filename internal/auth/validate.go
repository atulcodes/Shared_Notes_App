package auth

import (
	"net/mail"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/atulcodes/Shared_Notes_App/internal/apperr"
)

var (
	usernameRe      = regexp.MustCompile(`^[a-z0-9][a-z0-9_.-]{2,31}$`)
	usernameCharsRe = regexp.MustCompile(`^[a-z0-9_.-]*$`)
)

// Username length limits (also enforced by the users_username_format CHECK).
const (
	minUsernameLen = 3
	maxUsernameLen = 32
)

// NormalizeUsername trims and lower-cases a username (usernames are case-insensitive).
func NormalizeUsername(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

// NormalizeEmail trims and lower-cases an email address.
func NormalizeEmail(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

// ValidateUsername expects a normalized username.
func ValidateUsername(u string) error {
	if msg := usernameProblem(u); msg != "" {
		return apperr.New(apperr.Invalid, msg)
	}
	return nil
}

// usernameProblem explains, in plain words, what is wrong with a
// normalized username, or returns "" if it is valid.
func usernameProblem(u string) string {
	switch {
	case u == "":
		return "Choose a username"
	case !usernameCharsRe.MatchString(u):
		return "Use only a–z, 0–9, dots (.), dashes (-) and underscores (_)"
	case u[0] == '.' || u[0] == '_' || u[0] == '-':
		return "Start with a letter or a number"
	case len(u) < minUsernameLen:
		return "A bit longer: at least 3 characters"
	case len(u) > maxUsernameLen:
		return "Too long: at most 32 characters"
	case !usernameRe.MatchString(u):
		return "Use 3–32 letters, numbers, dots, dashes or underscores"
	}
	return ""
}

// ValidateEmail expects a normalized email.
func ValidateEmail(e string) error {
	if a, err := mail.ParseAddress(e); err != nil || a.Address != e || len(e) > 254 {
		return apperr.New(apperr.Invalid, "enter a valid email address")
	}
	return nil
}

func ValidatePassword(pw string) error {
	if utf8.RuneCountInString(pw) < 8 || len(pw) > 72 { // bcrypt uses at most 72 bytes
		return apperr.New(apperr.Invalid, "password must be 8–72 characters")
	}
	return nil
}

func ValidateName(n string) error {
	if n == "" || utf8.RuneCountInString(n) > 80 {
		return apperr.New(apperr.Invalid, "name must be 1–80 characters")
	}
	return nil
}
