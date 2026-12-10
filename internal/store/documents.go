package store

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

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

// AppendUpdate durably records one Yjs update by userID and returns its
// sequence number. The note's updated_at and updated_by change with it.
func (s *Store) AppendUpdate(ctx context.Context, noteID string, userID int64, data []byte) (int64, error) {
	var seq int64
	err := s.pool.QueryRow(ctx, `
		WITH touch AS (UPDATE notes SET updated_at = now(), updated_by = $3 WHERE id = $1)
		INSERT INTO note_updates(note_id, data) VALUES ($1, $2) RETURNING seq`, noteID, data, userID).Scan(&seq)
	return seq, err
}

// SaveSnapshot replaces the compacted state with one that includes every update
// up to seq, and drops those updates. Stale snapshots (seq older than the
// stored one) are ignored; returns whether it was applied.
func (s *Store) SaveSnapshot(ctx context.Context, noteID string, seq int64, ydoc []byte, title, preview string) (bool, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `
		UPDATE notes SET ydoc=$3, snapshot_seq=$2, title=$4, preview=$5
		WHERE id=$1 AND snapshot_seq <= $2`, noteID, seq, ydoc, title, preview)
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
