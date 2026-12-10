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
	Role      string    `json:"role"`
	OwnerID   int64     `json:"ownerId"`
	OwnerName string    `json:"ownerName"`
	UpdatedAt time.Time `json:"updatedAt"`
}

func (s *Store) CreateNote(ctx context.Context, id string, ownerID int64) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `INSERT INTO notes(id, owner_id) VALUES ($1,$2)`, id, ownerID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO note_access(note_id, user_id, role) VALUES ($1,$2,'owner')`, id, ownerID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *Store) ListNotes(ctx context.Context, userID int64) ([]NoteSummary, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT n.id::text, n.title, left(n.content, 160), a.role, o.name, n.updated_at,
		       EXISTS(SELECT 1 FROM note_access x WHERE x.note_id = n.id AND x.role = 'editor')
		FROM note_access a
		JOIN notes n ON n.id = a.note_id
		JOIN users o ON o.id = n.owner_id
		WHERE a.user_id = $1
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
		SELECT n.id::text, n.title, COALESCE(a.role, 'admin'), n.owner_id, o.name, n.updated_at
		FROM notes n
		JOIN users o ON o.id = n.owner_id
		LEFT JOIN note_access a ON a.note_id = n.id AND a.user_id = $2
		WHERE n.id = $1 AND (a.user_id IS NOT NULL OR $3)`, noteID, u.ID, u.Can(rbac.AccessAllNotes)).
		Scan(&m.ID, &m.Title, &m.Role, &m.OwnerID, &m.OwnerName, &m.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return NoteMeta{}, ErrNotFound
	}
	return m, err
}

func (s *Store) HasAccess(ctx context.Context, noteID string, userID int64) (bool, error) {
	var ok bool
	err := s.pool.QueryRow(ctx,
		`SELECT EXISTS(SELECT 1 FROM note_access WHERE note_id=$1 AND user_id=$2)`, noteID, userID).Scan(&ok)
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
		SELECT u.id, u.username, u.name, a.role FROM note_access a JOIN users u ON u.id = a.user_id
		WHERE a.note_id = $1 ORDER BY (a.role = 'owner') DESC, a.created_at`, noteID)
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

// AddCollaborator grants edit access to the user with the given username.
func (s *Store) AddCollaborator(ctx context.Context, noteID, username string) (Collaborator, error) {
	var c Collaborator
	err := s.pool.QueryRow(ctx, `SELECT id, username, name FROM users WHERE username=$1`, username).
		Scan(&c.ID, &c.Username, &c.Name)
	if errors.Is(err, pgx.ErrNoRows) {
		return c, ErrNotFound
	}
	if err != nil {
		return c, err
	}
	tag, err := s.pool.Exec(ctx, `
		INSERT INTO note_access(note_id, user_id, role) VALUES ($1,$2,'editor')
		ON CONFLICT DO NOTHING`, noteID, c.ID)
	if err != nil {
		return c, err
	}
	if tag.RowsAffected() == 0 {
		return c, ErrAlreadyShared
	}
	c.Role = "editor"
	return c, nil
}

// RemoveCollaborator revokes an editor's access (the owner row cannot be removed).
func (s *Store) RemoveCollaborator(ctx context.Context, noteID string, userID int64) error {
	tag, err := s.pool.Exec(ctx,
		`DELETE FROM note_access WHERE note_id=$1 AND user_id=$2 AND role='editor'`, noteID, userID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}
