CREATE EXTENSION IF NOT EXISTS citext;

CREATE TABLE users (
    id            BIGSERIAL PRIMARY KEY,
    email         CITEXT NOT NULL UNIQUE,
    name          TEXT   NOT NULL,
    password_hash TEXT   NOT NULL,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Opaque session tokens; only the SHA-256 of the token is stored.
CREATE TABLE sessions (
    token_hash BYTEA PRIMARY KEY,
    user_id    BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    expires_at TIMESTAMPTZ NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX sessions_user_idx ON sessions(user_id);
CREATE INDEX sessions_expires_idx ON sessions(expires_at);

CREATE TABLE notes (
    id            UUID PRIMARY KEY,
    owner_id      BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    title         TEXT   NOT NULL DEFAULT '',
    content       TEXT   NOT NULL DEFAULT '',   -- plain-text projection for listing/preview
    ydoc          BYTEA,                         -- compacted Yjs document state
    snapshot_seq  BIGINT NOT NULL DEFAULT 0,     -- updates with seq <= this are folded into ydoc
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Who may open/edit a note. The owner also has a row (role = 'owner').
CREATE TABLE note_access (
    note_id    UUID   NOT NULL REFERENCES notes(id) ON DELETE CASCADE,
    user_id    BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    role       TEXT   NOT NULL CHECK (role IN ('owner', 'editor')),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (note_id, user_id)
);
CREATE INDEX note_access_user_idx ON note_access(user_id);

-- Yjs updates received since the last snapshot. Compacted by snapshots.
CREATE TABLE note_updates (
    seq        BIGSERIAL PRIMARY KEY,
    note_id    UUID  NOT NULL REFERENCES notes(id) ON DELETE CASCADE,
    data       BYTEA NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX note_updates_note_seq_idx ON note_updates(note_id, seq);
