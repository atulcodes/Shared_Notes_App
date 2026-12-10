-- Who made a note's latest edit, shown as "Edited 5 min ago by Bob".
--
-- One fact, stored once, next to updated_at (the time of that same edit).
-- It can't be derived: note_updates rows never recorded an author, and
-- compaction deletes them. The name is never copied here; readers join
-- users. NULL means unknown: edits made before this migration (guessing
-- the owner would be wrong for shared notes and admin edits), or the
-- editor's account has since been deleted.
ALTER TABLE notes ADD COLUMN updated_by BIGINT REFERENCES users(id) ON DELETE SET NULL;

-- Deleting a user (by an admin, or the unactivated-account cleanup, which
-- deletes in batches) must find the notes that point at them.
CREATE INDEX notes_updated_by_idx ON notes(updated_by) WHERE updated_by IS NOT NULL;
