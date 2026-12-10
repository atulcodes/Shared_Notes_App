package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// verifyCooldown limits verification emails per account (anti email-bombing).
const verifyCooldown = time.Minute

// CreateEmailVerification stores a token that verifies email for the user.
// Earlier tokens stay valid until they expire, so an older email still works.
// Returns ErrTooSoon if one was created within the cooldown.
func (s *Store) CreateEmailVerification(ctx context.Context, userID int64, email string, tokenHash []byte, expires time.Time) error {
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
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM email_verifications WHERE user_id=$1 AND created_at > now() - $2::interval)`,
		userID, verifyCooldown.String()).Scan(&recent); err != nil {
		return err
	}
	if recent {
		return ErrTooSoon
	}
	if _, err := tx.Exec(ctx, `INSERT INTO email_verifications(token_hash, user_id, email, expires_at) VALUES ($1,$2,$3,$4)`,
		tokenHash, userID, email, expires); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// ConsumeEmailVerification marks the user's email verified using a valid,
// unexpired token for their current email, and invalidates their other
// tokens. Returns ErrNotFound for an unknown or expired token (or one sent
// to an email the user has since changed), and ErrEmailTaken if another
// account already verified this email.
func (s *Store) ConsumeEmailVerification(ctx context.Context, tokenHash []byte) (User, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return User{}, err
	}
	defer tx.Rollback(ctx)
	var userID int64
	var email string
	err = tx.QueryRow(ctx, `
		SELECT user_id, email FROM email_verifications
		WHERE token_hash=$1 AND expires_at > now()
		FOR UPDATE`, tokenHash).Scan(&userID, &email)
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, ErrNotFound
	}
	if err != nil {
		return User{}, err
	}
	var u User
	err = scanUser(tx.QueryRow(ctx, `
		UPDATE users AS u SET email_verified_at = coalesce(u.email_verified_at, now())
		WHERE id=$1 AND email=$2
		RETURNING `+userCols, userID, email), &u)
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, ErrNotFound
	}
	if uniqueConstraint(err) == "users_verified_email_key" {
		return User{}, ErrEmailTaken
	}
	if err != nil {
		return User{}, err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM email_verifications WHERE user_id=$1`, userID); err != nil {
		return User{}, err
	}
	return u, tx.Commit(ctx)
}

func (s *Store) DeleteExpiredEmailVerifications(ctx context.Context) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM email_verifications WHERE expires_at <= now()`)
	return err
}
