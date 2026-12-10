package store

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/atulcodes/Shared_Notes_App/internal/rbac"
	"github.com/jackc/pgx/v5"
)

type NoteSummary struct {
	ID        string    `json:"id"`
	Title     string    `json:"title"`
	Preview   string    `json:"preview"`
	Role      string    `json:"role"`
	OwnerName string    `json:"ownerName"`
	Shared    bool      `json:"shared"`
	UpdatedAt time.Time `json:"updatedAt"`
}

type NoteMeta struct {
	ID        string    `json:"id"`
	Title     string    `json:"title"`
	Role      string    `json:"role"`    // owner | editor | viewer | admin (access only through rbac.AccessAllNotes)
	CanEdit   bool      `json:"canEdit"` // set by the notes service`
	OwnerID   int64     `json:"ownerId"`
	OwnerName string    `json:"ownerName"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// PreviewRunes is how much of a note's text is kept for list previews.
const PreviewRunes = 200

func (s *Store) CreateNote(ctx context.Context, id string, ownerID int64) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO notes(id, owner_id) VALUES ($1,$2)`, id, ownerID)
	return err
}

func (s *Store) ListNotes(ctx context.Context, userID int64) ([]NoteSummary, error) {
	rows, err := s.pool.Query(ctx, `
		WITH mine AS (
			SELECT id AS note_id, 'owner' AS role FROM notes WHERE owner_id = $1
			UNION ALL
			SELECT note_id, role FROM note_access WHERE user_id = $1)
		SELECT n.id::text, n.title, n.preview, m.role, `+displayName("o")+`, n.updated_at,
		       EXISTS(SELECT 1 FROM note_access x WHERE x.note_id = n.id)
		FROM mine m
		JOIN notes n ON n.id = m.note_id
		JOIN users o ON o.id = n.owner_id
		ORDER BY n.updated_at DESC
		LIMIT 500`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []NoteSummary{}
	for rows.Next() {
		var n NoteSummary
		if err := rows.Scan(&n.ID, &n.Title, &n.Preview, &n.Role, &n.OwnerName, &n.UpdatedAt, &n.Shared); err != nil {
			return nil, err
		}
		n.Preview = strings.Join(strings.Fields(n.Preview), " ")
		out = append(out, n)
	}
	return out, rows.Err()
}

// NoteForUser returns note metadata if the user has access, else ErrNotFound.
// Users with rbac.AccessAllNotes can open every note; where they have no
// explicit access row their role is reported as "admin".
func (s *Store) NoteForUser(ctx context.Context, noteID string, u User) (NoteMeta, error) {
	var m NoteMeta
	err := s.pool.QueryRow(ctx, `
		SELECT n.id::text, n.title,
		       CASE WHEN n.owner_id = $2 THEN 'owner' ELSE COALESCE(a.role, 'admin') END,
		       n.owner_id, `+displayName("o")+`, n.updated_at
		FROM notes n
		JOIN users o ON o.id = n.owner_id
		LEFT JOIN note_access a ON a.note_id = n.id AND a.user_id = $2
		WHERE n.id = $1 AND (n.owner_id = $2 OR a.user_id IS NOT NULL OR $3)`, noteID, u.ID, u.Can(rbac.AccessAllNotes)).
		Scan(&m.ID, &m.Title, &m.Role, &m.OwnerID, &m.OwnerName, &m.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return NoteMeta{}, ErrNotFound
	}
	return m, err
}

func (s *Store) HasAccess(ctx context.Context, noteID string, userID int64) (bool, error) {
	var ok bool
	err := s.pool.QueryRow(ctx, `
		SELECT EXISTS(SELECT 1 FROM notes WHERE id=$1 AND owner_id=$2)
		    OR EXISTS(SELECT 1 FROM note_access WHERE note_id=$1 AND user_id=$2)`, noteID, userID).Scan(&ok)
	return ok, err
}

func (s *Store) DeleteNote(ctx context.Context, noteID string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM notes WHERE id=$1`, noteID)
	return err
}

// Collaborator is another user as seen by people sharing a note: no email.
type Collaborator struct {
	ID       int64  `json:"id"`
	Username string `json:"username"`
	Name     string `json:"name"`
	Role     string `json:"role"`
}

func (s *Store) Collaborators(ctx context.Context, noteID string) ([]Collaborator, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, username, name, role FROM (
			SELECT u.id, u.username, `+displayName("u")+` AS name, 'owner' AS role, 0 AS ord, n.created_at
			FROM notes n JOIN users u ON u.id = n.owner_id WHERE n.id = $1
			UNION ALL
			SELECT u.id, u.username, `+displayName("u")+`, a.role, 1, a.created_at
			FROM note_access a JOIN users u ON u.id = a.user_id WHERE a.note_id = $1) people
		ORDER BY ord, created_at`, noteID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Collaborator{}
	for rows.Next() {
		var c Collaborator
		if err := rows.Scan(&c.ID, &c.Username, &c.Name, &c.Role); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// Note access roles. RoleOwner is derived from notes.owner_id; sharing
// stores RoleEditor or RoleViewer in note_access.
const (
	RoleOwner  = "owner"
	RoleEditor = "editor" // view and edit
	RoleViewer = "viewer" // view only
)

// AddCollaborator grants role (RoleEditor or RoleViewer) to the active
// user with the given username. Unactivated accounts are reported as
// ErrNotFound, like unknown usernames.
func (s *Store) AddCollaborator(ctx context.Context, noteID, username, role string) (Collaborator, error) {
	var c Collaborator
	err := s.pool.QueryRow(ctx,
		`SELECT u.id, u.username, `+displayName("u")+` FROM users u WHERE u.username=$1 AND u.email_verified_at IS NOT NULL`, username).
		Scan(&c.ID, &c.Username, &c.Name)
	if errors.Is(err, pgx.ErrNoRows) {
		return c, ErrNotFound
	}
	if err != nil {
		return c, err
	}
	// The owner already has access, so isn't added as a collaborator.
	tag, err := s.pool.Exec(ctx, `
		INSERT INTO note_access(note_id, user_id, role)
		SELECT $1, $2, $3 WHERE NOT EXISTS (SELECT 1 FROM notes WHERE id=$1 AND owner_id=$2)
		ON CONFLICT DO NOTHING`, noteID, c.ID, role)
	if err != nil {
		return c, err
	}
	if tag.RowsAffected() == 0 {
		return c, ErrAlreadyShared
	}
	c.Role = role
	return c, nil
}

// SetCollaboratorRole changes a collaborator's role (the owner isn't one).
func (s *Store) SetCollaboratorRole(ctx context.Context, noteID string, userID int64, role string) (Collaborator, error) {
	var c Collaborator
	err := s.pool.QueryRow(ctx, `
		WITH a AS (
			UPDATE note_access SET role=$3 WHERE note_id=$1 AND user_id=$2
			RETURNING user_id, role)
		SELECT u.id, u.username, `+displayName("u")+`, a.role FROM a JOIN users u ON u.id = a.user_id`,
		noteID, userID, role).Scan(&c.ID, &c.Username, &c.Name, &c.Role)
	if errors.Is(err, pgx.ErrNoRows) {
		return c, ErrNotFound
	}
	return c, err
}

// RemoveCollaborator revokes a collaborator's access (an owner can't be removed).
func (s *Store) RemoveCollaborator(ctx context.Context, noteID string, userID int64) error {
	tag, err := s.pool.Exec(ctx,
		`DELETE FROM note_access WHERE note_id=$1 AND user_id=$2`, noteID, userID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}
