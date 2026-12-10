package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// verifyCooldown limits verification emails per account (anti email-bombing).
const verifyCooldown = time.Minute

// CreateEmailVerification stores a token that verifies email for the user:
// activating the account, or (for an active account) changing its email.
// Earlier links for the same email stay valid until they expire; links for
// any other email (an earlier change request) stop working.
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
	if _, err := tx.Exec(ctx, `DELETE FROM email_verifications WHERE user_id=$1 AND email <> $2`, userID, email); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO email_verifications(token_hash, user_id, email, expires_at) VALUES ($1,$2,$3,$4)`,
		tokenHash, userID, email, expires); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// Verified is the result of consuming a verification token.
type Verified struct {
	User      User
	Activated bool // this verification activated the account (else: email changed or re-verified)
}

// ConsumeEmailVerification sets the user's email to the one the token was
// sent to and marks it verified, which activates a new account or completes
// an email change. All the user's tokens are then invalidated. Returns
// ErrNotFound for an unknown or expired token, and ErrEmailTaken if another
// account already verified that email.
func (s *Store) ConsumeEmailVerification(ctx context.Context, tokenHash []byte) (Verified, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Verified{}, err
	}
	defer tx.Rollback(ctx)
	var userID int64
	var email string
	var wasActive bool
	err = tx.QueryRow(ctx, `
		SELECT v.user_id, v.email, u.email_verified_at IS NOT NULL
		FROM email_verifications v JOIN users u ON u.id = v.user_id
		WHERE v.token_hash=$1 AND v.expires_at > now()
		FOR UPDATE`, tokenHash).Scan(&userID, &email, &wasActive)
	if errors.Is(err, pgx.ErrNoRows) {
		return Verified{}, ErrNotFound
	}
	if err != nil {
		return Verified{}, err
	}
	var v Verified
	err = scanUser(tx.QueryRow(ctx, `
		UPDATE users AS u SET email = $2, email_verified_at = now()
		WHERE id=$1
		RETURNING `+userCols, userID, email), &v.User)
	if uniqueConstraint(err) == "users_verified_email_key" {
		return Verified{}, ErrEmailTaken
	}
	if err != nil {
		return Verified{}, err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM email_verifications WHERE user_id=$1`, userID); err != nil {
		return Verified{}, err
	}
	v.Activated = !wasActive
	return v, tx.Commit(ctx)
}

func (s *Store) DeleteExpiredEmailVerifications(ctx context.Context) (int64, error) {
	tag, err := s.pool.Exec(ctx, `DELETE FROM email_verifications WHERE expires_at <= now()`)
	return tag.RowsAffected(), err
}
