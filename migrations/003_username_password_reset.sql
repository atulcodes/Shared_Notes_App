-- Users sign in with a username; email is kept (private) for password resets.

ALTER TABLE users ADD COLUMN username CITEXT;

-- Backfill existing accounts from the email's local part, made unique.
WITH base AS (
    SELECT id, lower(regexp_replace(split_part(email::text, '@', 1), '[^a-zA-Z0-9_.-]', '', 'g')) AS b
    FROM users
), cleaned AS (
    SELECT id, CASE WHEN length(b) < 3 OR b !~ '^[a-z0-9]' THEN 'user' || id ELSE left(b, 24) END AS b
    FROM base
), ranked AS (
    SELECT id, b, row_number() OVER (PARTITION BY b ORDER BY id) AS rn FROM cleaned
)
UPDATE users u
SET username = CASE WHEN r.rn = 1 THEN r.b ELSE r.b || '_' || u.id END
FROM ranked r
WHERE r.id = u.id;

ALTER TABLE users
    ALTER COLUMN username SET NOT NULL,
    ADD CONSTRAINT users_username_key UNIQUE (username),
    ADD CONSTRAINT users_username_format CHECK (username::text ~ '^[a-z0-9][a-z0-9_.-]{2,31}$');

-- Single-use password reset tokens; only the SHA-256 of a token is stored.
CREATE TABLE password_resets (
    token_hash BYTEA PRIMARY KEY,
    user_id    BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    expires_at TIMESTAMPTZ NOT NULL,
    used_at    TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX password_resets_user_idx ON password_resets(user_id, created_at DESC);
CREATE INDEX password_resets_expires_idx ON password_resets(expires_at);
