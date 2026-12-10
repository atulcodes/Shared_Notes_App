package store

import (
	"context"
	"errors"

	"github.com/atulcodes/Shared_Notes_App/internal/rbac"
	"github.com/jackc/pgx/v5"
)

type User struct {
	ID       int64         `json:"id"`
	Username string        `json:"username"`
	Email    string        `json:"email"` // private: only shown to the user and to admins
	Name     string        `json:"name"`
	Type     rbac.UserType `json:"userType"`
}

// userCols selects the columns scanned by scanUser, from a table aliased u.
const userCols = `u.id, u.username, u.email, u.name, u.user_type`

func scanUser(row pgx.Row, u *User, extra ...any) error {
	return row.Scan(append([]any{&u.ID, &u.Username, &u.Email, &u.Name, &u.Type}, extra...)...)
}

// Can reports whether the user's type grants the permission.
func (u User) Can(p rbac.Permission) bool { return u.Type.Can(p) }

type NewUser struct {
	Username, Email, Name, PasswordHash string
	Type                                rbac.UserType
}

func (s *Store) CreateUser(ctx context.Context, n NewUser) (User, error) {
	var u User
	err := scanUser(s.pool.QueryRow(ctx, `
		INSERT INTO users AS u (username, email, name, password_hash, user_type) VALUES ($1,$2,$3,$4,$5)
		RETURNING `+userCols, n.Username, n.Email, n.Name, n.PasswordHash, n.Type), &u)
	switch uniqueConstraint(err) {
	case "users_username_key":
		return User{}, ErrUsernameTaken
	case "users_email_key":
		return User{}, ErrEmailTaken
	}
	return u, err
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

// UserByEmail looks a user up by their (recovery) email.
func (s *Store) UserByEmail(ctx context.Context, email string) (User, error) {
	var u User
	err := scanUser(s.pool.QueryRow(ctx, `SELECT `+userCols+` FROM users u WHERE u.email=$1`, email), &u)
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
