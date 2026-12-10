-- Normalise the schema: store each fact once, and nothing that isn't read.
--
-- 1. Ownership lives only in notes.owner_id. note_access used to repeat it
--    as a role='owner' row; it now holds shares only (editor / viewer).
-- 2. notes.content held the note's full plain text, but only a short
--    preview was ever read (the Yjs state in ydoc is the real content).
--    It becomes notes.preview, capped at 200 characters.
-- 3. users.name repeated the username when no display name was given.
--    It is now NULL in that case; readers fall back to the username.
-- 4. password_resets.used_at kept used tokens around. Tokens are now
--    deleted when used, which is what makes them single-use.
-- 5. Indexes nothing queries are dropped; notes(owner_id), which deleting
--    a user and the unactivated-account cleanup look up, is added.

-- 1
DELETE FROM note_access WHERE role = 'owner';
ALTER TABLE note_access DROP CONSTRAINT note_access_role_check;
ALTER TABLE note_access ADD CONSTRAINT note_access_role_check CHECK (role IN ('editor', 'viewer'));
CREATE INDEX notes_owner_idx ON notes(owner_id);

-- 2
ALTER TABLE notes RENAME COLUMN content TO preview;
UPDATE notes SET preview = left(preview, 200) WHERE length(preview) > 200;
ALTER TABLE notes ADD CONSTRAINT notes_preview_len CHECK (length(preview) <= 200);

-- 3
ALTER TABLE users ALTER COLUMN name DROP NOT NULL;
UPDATE users SET name = NULL WHERE name = username::text OR name = '';
ALTER TABLE users ADD CONSTRAINT users_name_not_blank CHECK (name <> '');

-- 4
DELETE FROM password_resets WHERE used_at IS NOT NULL;
ALTER TABLE password_resets DROP COLUMN used_at;

-- 5
DROP INDEX users_email_idx;     -- lookups by email only ever want the verified one (users_verified_email_key)
DROP INDEX users_user_type_idx; -- no query filters by user type
