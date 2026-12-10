package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// ErrResetTooSoon means a reset was requested for this user very recently.
var ErrResetTooSoon = errors.New("password reset requested too recently")

// resetCooldown limits reset emails per account (anti email-bombing).
const resetCooldown = time.Minute

// CreatePasswordReset stores a new reset token for the user, invalidating
// any earlier unused ones.
func (s *Store) CreatePasswordReset(ctx context.Context, userID int64, tokenHash []byte, expires time.Time) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	// Serialise concurrent requests for the same user.
	if _, err := tx.Exec(ctx, `SELECT 1 FROM users WHERE id=$1 FOR UPDATE`, userID); err != nil {
		return err
	}
	var recent bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM password_resets WHERE user_id=$1 AND created_at > now() - $2::interval)`,
		userID, resetCooldown.String()).Scan(&recent); err != nil {
		return err
	}
	if recent {
		return ErrResetTooSoon
	}
	if _, err := tx.Exec(ctx, `DELETE FROM password_resets WHERE user_id=$1 AND used_at IS NULL`, userID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO password_resets(token_hash, user_id, expires_at) VALUES ($1,$2,$3)`,
		tokenHash, userID, expires); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// ConsumePasswordReset sets a new password using a valid, unused, unexpired
// token, marks it used and signs the user out everywhere. Returns
// ErrNotFound if the token is invalid or expired.
func (s *Store) ConsumePasswordReset(ctx context.Context, tokenHash []byte, newPasswordHash string) (User, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return User{}, err
	}
	defer tx.Rollback(ctx)
	var userID int64
	err = tx.QueryRow(ctx, `
		SELECT user_id FROM password_resets
		WHERE token_hash=$1 AND used_at IS NULL AND expires_at > now()
		FOR UPDATE`, tokenHash).Scan(&userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, ErrNotFound
	}
	if err != nil {
		return User{}, err
	}
	if _, err := tx.Exec(ctx, `UPDATE password_resets SET used_at=now() WHERE user_id=$1 AND used_at IS NULL`, userID); err != nil {
		return User{}, err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM sessions WHERE user_id=$1`, userID); err != nil {
		return User{}, err
	}
	var u User
	if err := scanUser(tx.QueryRow(ctx, `UPDATE users AS u SET password_hash=$2 WHERE id=$1 RETURNING `+userCols,
		userID, newPasswordHash), &u); err != nil {
		return User{}, err
	}
	return u, tx.Commit(ctx)
}

func (s *Store) DeleteExpiredPasswordResets(ctx context.Context) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM password_resets WHERE expires_at <= now() - interval '1 day'`)
	return err
}
