// Package store is the PostgreSQL persistence layer.
package store

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/atulcodes/Shared_Notes_App/internal/rbac"
	"github.com/atulcodes/Shared_Notes_App/migrations"
)

var (
	ErrNotFound      = errors.New("not found")
	ErrEmailTaken    = errors.New("email already registered")
	ErrUsernameTaken = errors.New("username already taken")
	ErrAlreadyShared = errors.New("note already shared with this user")
)

type Store struct {
	pool *pgxpool.Pool
}

func New(ctx context.Context, url string, maxConns int32) (*Store, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, fmt.Errorf("parse database url: %w", err)
	}
	cfg.MaxConns = maxConns
	cfg.MaxConnIdleTime = 5 * time.Minute
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}
	// Wait briefly for the database (useful under docker-compose).
	var pingErr error
	for i := 0; i < 30; i++ {
		if pingErr = pool.Ping(ctx); pingErr == nil {
			return &Store{pool: pool}, nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(time.Second):
		}
	}
	pool.Close()
	return nil, fmt.Errorf("database unreachable: %w", pingErr)
}

func (s *Store) Close()                         { s.pool.Close() }
func (s *Store) Ping(ctx context.Context) error { return s.pool.Ping(ctx) }

// Migrate applies embedded *.sql migrations in lexical order, once each.
// An advisory lock makes it safe when several instances start together.
func (s *Store) Migrate(ctx context.Context) error {
	conn, err := s.pool.Acquire(ctx)
	if err != nil {
		return err
	}
	defer conn.Release()
	if _, err := conn.Exec(ctx, `SELECT pg_advisory_lock(727274)`); err != nil {
		return err
	}
	defer conn.Exec(context.Background(), `SELECT pg_advisory_unlock(727274)`)

	if _, err := conn.Exec(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
		name TEXT PRIMARY KEY, applied_at TIMESTAMPTZ NOT NULL DEFAULT now())`); err != nil {
		return err
	}
	names, err := fs.Glob(migrations.FS, "*.sql")
	if err != nil {
		return err
	}
	sort.Strings(names)
	for _, name := range names {
		var exists bool
		if err := conn.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM schema_migrations WHERE name=$1)`, name).Scan(&exists); err != nil {
			return err
		}
		if exists {
			continue
		}
		sqlBytes, err := migrations.FS.ReadFile(name)
		if err != nil {
			return err
		}
		tx, err := conn.Begin(ctx)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, string(sqlBytes)); err != nil {
			tx.Rollback(ctx)
			return fmt.Errorf("migration %s: %w", name, err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO schema_migrations(name) VALUES ($1)`, name); err != nil {
			tx.Rollback(ctx)
			return err
		}
		if err := tx.Commit(ctx); err != nil {
			return err
		}
	}
	return nil
}

// ---------- users & sessions ----------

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

func (s *Store) CreateSession(ctx context.Context, tokenHash []byte, userID int64, expires time.Time) error {
	_, err := s.pool.Exec(ctx,
		`INSERT INTO sessions(token_hash, user_id, expires_at) VALUES ($1,$2,$3)`, tokenHash, userID, expires)
	return err
}

func (s *Store) UserBySession(ctx context.Context, tokenHash []byte) (User, error) {
	var u User
	err := scanUser(s.pool.QueryRow(ctx, `
		SELECT `+userCols+` FROM sessions s JOIN users u ON u.id = s.user_id
		WHERE s.token_hash=$1 AND s.expires_at > now()`, tokenHash), &u)
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, ErrNotFound
	}
	return u, err
}

func (s *Store) DeleteSession(ctx context.Context, tokenHash []byte) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM sessions WHERE token_hash=$1`, tokenHash)
	return err
}

func (s *Store) DeleteExpiredSessions(ctx context.Context) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM sessions WHERE expires_at <= now()`)
	return err
}

// ---------- notes ----------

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

// UserType returns the user's type (ErrNotFound if the user doesn't exist).
func (s *Store) UserType(ctx context.Context, userID int64) (rbac.UserType, error) {
	var t rbac.UserType
	err := s.pool.QueryRow(ctx, `SELECT user_type FROM users WHERE id=$1`, userID).Scan(&t)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNotFound
	}
	return t, err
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

// ---------- administration ----------

// PromoteAdmins makes the given (lower-case) emails admins; used to
// bootstrap admins from configuration.
func (s *Store) PromoteAdmins(ctx context.Context, emails []string) error {
	if len(emails) == 0 {
		return nil
	}
	_, err := s.pool.Exec(ctx, `UPDATE users SET user_type = $2 WHERE email = ANY($1::citext[]) AND user_type <> $2`,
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
		       count(*) FILTER (WHERE a.role = 'owner'), count(*) FILTER (WHERE a.role = 'editor')
		FROM users u LEFT JOIN note_access a ON a.user_id = u.id
		WHERE $1 = '' OR u.username ILIKE '%' || $1 || '%' OR u.email ILIKE '%' || $1 || '%' OR u.name ILIKE '%' || $1 || '%'
		GROUP BY u.id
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
	Editors    int       `json:"editors"`
	UpdatedAt  time.Time `json:"updatedAt"`
}

func (s *Store) ListAllNotes(ctx context.Context, query string) ([]AdminNote, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT n.id::text, n.title, left(n.content, 120), n.owner_id, o.name, o.username, o.email, n.updated_at,
		       (SELECT count(*) FROM note_access x WHERE x.note_id = n.id AND x.role = 'editor')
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

// ---------- collaborative document state ----------

type Update struct {
	Seq  int64
	Data []byte
}

// LoadDoc returns the compacted snapshot plus every update recorded after it.
func (s *Store) LoadDoc(ctx context.Context, noteID string) (snapshot []byte, snapshotSeq int64, updates []Update, err error) {
	err = s.pool.QueryRow(ctx, `SELECT ydoc, snapshot_seq FROM notes WHERE id=$1`, noteID).Scan(&snapshot, &snapshotSeq)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, 0, nil, ErrNotFound
	}
	if err != nil {
		return nil, 0, nil, err
	}
	rows, err := s.pool.Query(ctx,
		`SELECT seq, data FROM note_updates WHERE note_id=$1 AND seq > $2 ORDER BY seq`, noteID, snapshotSeq)
	if err != nil {
		return nil, 0, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var u Update
		if err := rows.Scan(&u.Seq, &u.Data); err != nil {
			return nil, 0, nil, err
		}
		updates = append(updates, u)
	}
	return snapshot, snapshotSeq, updates, rows.Err()
}

// AppendUpdate durably records one Yjs update and returns its sequence number.
func (s *Store) AppendUpdate(ctx context.Context, noteID string, data []byte) (int64, error) {
	var seq int64
	err := s.pool.QueryRow(ctx, `
		WITH touch AS (UPDATE notes SET updated_at = now() WHERE id = $1)
		INSERT INTO note_updates(note_id, data) VALUES ($1, $2) RETURNING seq`, noteID, data).Scan(&seq)
	return seq, err
}

// SaveSnapshot replaces the compacted state with one that includes every update
// up to seq, and drops those updates. Stale snapshots (seq older than the
// stored one) are ignored; returns whether it was applied.
func (s *Store) SaveSnapshot(ctx context.Context, noteID string, seq int64, ydoc []byte, title, content string) (bool, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `
		UPDATE notes SET ydoc=$3, snapshot_seq=$2, title=$4, content=$5
		WHERE id=$1 AND snapshot_seq <= $2`, noteID, seq, ydoc, title, content)
	if err != nil {
		return false, err
	}
	if tag.RowsAffected() == 0 {
		return false, nil
	}
	if _, err := tx.Exec(ctx, `DELETE FROM note_updates WHERE note_id=$1 AND seq <= $2`, noteID, seq); err != nil {
		return false, err
	}
	return true, tx.Commit(ctx)
}

// uniqueConstraint returns the violated constraint's name for a unique
// violation, or "" for any other error.
func uniqueConstraint(err error) string {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return pgErr.ConstraintName
	}
	return ""
}

// singletonLockKey guards "only one app instance serves at a time". Live
// collaboration state (per-note hubs) lives in process memory, so two
// instances serving the same note concurrently could lose edits.
const singletonLockKey = 727275

// AcquireSingleton blocks until this process holds the instance lock. The
// returned channel is closed if the lock is lost (connection dropped, e.g. a
// database failover); the caller must stop serving then.
func (s *Store) AcquireSingleton(ctx context.Context, log func(msg string)) (lost <-chan struct{}, release func(), err error) {
	pc, err := s.pool.Acquire(ctx)
	if err != nil {
		return nil, nil, err
	}
	conn := pc.Hijack() // keep this connection out of the pool for the process lifetime
	for {
		var ok bool
		if err := conn.QueryRow(ctx, `SELECT pg_try_advisory_lock($1)`, singletonLockKey).Scan(&ok); err != nil {
			conn.Close(context.Background())
			return nil, nil, err
		}
		if ok {
			break
		}
		log("another instance is serving; waiting for it to stop")
		select {
		case <-ctx.Done():
			conn.Close(context.Background())
			return nil, nil, ctx.Err()
		case <-time.After(3 * time.Second):
		}
	}
	lostCh := make(chan struct{})
	stop := make(chan struct{})
	go func() {
		t := time.NewTicker(5 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
				pctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				err := conn.Ping(pctx)
				cancel()
				if err != nil {
					close(lostCh)
					return
				}
			}
		}
	}()
	var once sync.Once
	release = func() {
		once.Do(func() {
			close(stop)
			conn.Close(context.Background()) // closing the session releases the lock
		})
	}
	return lostCh, release, nil
}
