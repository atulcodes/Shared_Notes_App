package store

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/atulcodes/Shared_Notes_App/internal/rbac"
	"github.com/jackc/pgx/v5"
)

// PromoteAdmins makes the accounts that verified one of the given
// (lower-case) emails admins; used to bootstrap admins from configuration.
func (s *Store) PromoteAdmins(ctx context.Context, emails []string) error {
	if len(emails) == 0 {
		return nil
	}
	_, err := s.pool.Exec(ctx, `
		UPDATE users SET user_type = $2
		WHERE email = ANY($1::citext[]) AND email_verified_at IS NOT NULL AND user_type <> $2`,
		emails, rbac.Admin)
	return err
}

type AdminUser struct {
	User
	CreatedAt  time.Time `json:"createdAt"`
	OwnedNotes int       `json:"ownedNotes"`
	SharedWith int       `json:"sharedWith"` // notes shared with this user
}

func (s *Store) ListUsers(ctx context.Context, query string) ([]AdminUser, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT `+userCols+`, u.created_at,
		       (SELECT count(*) FROM notes n WHERE n.owner_id = u.id),
		       (SELECT count(*) FROM note_access a WHERE a.user_id = u.id)
		FROM users u
		WHERE $1 = '' OR u.username ILIKE '%' || $1 || '%' OR u.email ILIKE '%' || $1 || '%' OR u.name ILIKE '%' || $1 || '%'
		ORDER BY u.created_at DESC
		LIMIT 500`, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AdminUser{}
	for rows.Next() {
		var u AdminUser
		if err := scanUser(rows, &u.User, &u.CreatedAt, &u.OwnedNotes, &u.SharedWith); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

func (s *Store) SetUserType(ctx context.Context, userID int64, t rbac.UserType) (User, error) {
	var u User
	err := scanUser(s.pool.QueryRow(ctx, `UPDATE users AS u SET user_type=$2 WHERE id=$1 RETURNING `+userCols,
		userID, t), &u)
	if errors.Is(err, pgx.ErrNoRows) {
		return u, ErrNotFound
	}
	return u, err
}

// DeleteUser removes a user, their sessions, their access rows and every note
// they own. It returns the IDs of the deleted notes.
func (s *Store) DeleteUser(ctx context.Context, userID int64) ([]string, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	rows, err := tx.Query(ctx, `SELECT id::text FROM notes WHERE owner_id=$1`, userID)
	if err != nil {
		return nil, err
	}
	noteIDs, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}
	tag, err := tx.Exec(ctx, `DELETE FROM users WHERE id=$1`, userID)
	if err != nil {
		return nil, err
	}
	if tag.RowsAffected() == 0 {
		return nil, ErrNotFound
	}
	return noteIDs, tx.Commit(ctx)
}

type AdminNote struct {
	ID         string    `json:"id"`
	Title      string    `json:"title"`
	Preview    string    `json:"preview"`
	OwnerID    int64     `json:"ownerId"`
	OwnerName  string    `json:"ownerName"`
	OwnerUser  string    `json:"ownerUsername"`
	OwnerEmail string    `json:"ownerEmail"`
	Editors    int       `json:"editors"` // people it is shared with (editors and viewers)
	UpdatedAt  time.Time `json:"updatedAt"`
}

func (s *Store) ListAllNotes(ctx context.Context, query string) ([]AdminNote, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT n.id::text, n.title, n.preview, n.owner_id, `+displayName("o")+`, o.username, o.email, n.updated_at,
		       (SELECT count(*) FROM note_access x WHERE x.note_id = n.id)
		FROM notes n JOIN users o ON o.id = n.owner_id
		WHERE $1 = '' OR n.title ILIKE '%' || $1 || '%' OR o.username ILIKE '%' || $1 || '%' OR o.email ILIKE '%' || $1 || '%' OR o.name ILIKE '%' || $1 || '%'
		ORDER BY n.updated_at DESC
		LIMIT 500`, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AdminNote{}
	for rows.Next() {
		var n AdminNote
		if err := rows.Scan(&n.ID, &n.Title, &n.Preview, &n.OwnerID, &n.OwnerName, &n.OwnerUser, &n.OwnerEmail, &n.UpdatedAt, &n.Editors); err != nil {
			return nil, err
		}
		n.Preview = strings.Join(strings.Fields(n.Preview), " ")
		out = append(out, n)
	}
	return out, rows.Err()
}
