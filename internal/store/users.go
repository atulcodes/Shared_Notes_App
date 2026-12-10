package store

import (
	"context"
	"errors"
	"time"

	"github.com/atulcodes/Shared_Notes_App/internal/rbac"
	"github.com/jackc/pgx/v5"
)

type User struct {
	ID       int64         `json:"id"`
	Username string        `json:"username"`
	Email    string        `json:"email"` // private: only shown to the user and to admins
	Name     string        `json:"name"`
	Type     rbac.UserType `json:"userType"`
	// EmailVerified: the user proved they receive mail at Email, which
	// activates the account. Only active accounts can sign in or be shared
	// with; only verified emails are unique, receive reset links or grant admin.
	EmailVerified bool `json:"emailVerified"`
}

// userCols selects the columns scanned by scanUser, from a table aliased u.
// A user without a display name is shown by username.
var userCols = `u.id, u.username, u.email, ` + displayName("u") + `, u.user_type, u.email_verified_at IS NOT NULL`

// displayName is the SQL for a user's shown name (users.name is NULL when
// it would just repeat the username).
func displayName(alias string) string {
	return "coalesce(" + alias + ".name, " + alias + ".username::text)"
}

func scanUser(row pgx.Row, u *User, extra ...any) error {
	return row.Scan(append([]any{&u.ID, &u.Username, &u.Email, &u.Name, &u.Type, &u.EmailVerified}, extra...)...)
}

// Can reports whether the user's type grants the permission.
func (u User) Can(p rbac.Permission) bool { return u.Type.Can(p) }

// NewUser is an account to create. An empty Name means "show the username".
type NewUser struct {
	Username, Email, Name, PasswordHash string
	Type                                rbac.UserType
}

func (s *Store) CreateUser(ctx context.Context, n NewUser) (User, error) {
	var u User
	err := scanUser(s.pool.QueryRow(ctx, `
		INSERT INTO users AS u (username, email, name, password_hash, user_type) VALUES ($1,$2,NULLIF($3,''),$4,$5)
		RETURNING `+userCols, n.Username, n.Email, n.Name, n.PasswordHash, n.Type), &u)
	if uniqueConstraint(err) == "users_username_key" {
		return User{}, ErrUsernameTaken
	}
	return u, err
}

// TakenUsernames returns which of the candidates belong to an account
// (case-insensitive, like the username itself). One indexed lookup each.
func (s *Store) TakenUsernames(ctx context.Context, candidates []string) (map[string]bool, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT c FROM unnest($1::text[]) AS c
		WHERE EXISTS (SELECT 1 FROM users WHERE username = c::citext)`, candidates)
	if err != nil {
		return nil, err
	}
	taken := map[string]bool{}
	for rows.Next() {
		var c string
		if err := rows.Scan(&c); err != nil {
			return nil, err
		}
		taken[c] = true
	}
	return taken, rows.Err()
}

// UserByUsername returns the user and their password hash.
func (s *Store) UserByUsername(ctx context.Context, username string) (User, string, error) {
	var u User
	var hash string
	err := scanUser(s.pool.QueryRow(ctx, `SELECT `+userCols+`, u.password_hash FROM users u WHERE u.username=$1`, username), &u, &hash)
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, "", ErrNotFound
	}
	return u, hash, err
}

// UserByVerifiedEmail returns the one account that verified this email.
// Unverified claims to an email are ignored: anyone can type any address.
func (s *Store) UserByVerifiedEmail(ctx context.Context, email string) (User, error) {
	var u User
	err := scanUser(s.pool.QueryRow(ctx,
		`SELECT `+userCols+` FROM users u WHERE u.email=$1 AND u.email_verified_at IS NOT NULL`, email), &u)
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, ErrNotFound
	}
	return u, err
}

// UserType returns the user's type (ErrNotFound if the user doesn't exist).
func (s *Store) UserType(ctx context.Context, userID int64) (rbac.UserType, error) {
	var t rbac.UserType
	err := s.pool.QueryRow(ctx, `SELECT user_type FROM users WHERE id=$1`, userID).Scan(&t)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNotFound
	}
	return t, err
}

// DeleteUnactivatedUsers deletes accounts that never verified their email,
// were created before cutoff and own no notes, freeing their usernames.
// It returns how many were deleted.
func (s *Store) DeleteUnactivatedUsers(ctx context.Context, cutoff time.Time) (int64, error) {
	tag, err := s.pool.Exec(ctx, `
		DELETE FROM users u
		WHERE u.email_verified_at IS NULL AND u.created_at < $1
		  AND NOT EXISTS (SELECT 1 FROM notes n WHERE n.owner_id = u.id)`, cutoff)
	return tag.RowsAffected(), err
}
