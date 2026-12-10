-- Email verification. An unverified email proves nothing, so it must not
-- block the real owner: uniqueness now applies only to verified emails.
-- Existing accounts start unverified and are asked to verify in the app.

ALTER TABLE users ADD COLUMN email_verified_at TIMESTAMPTZ;

ALTER TABLE users DROP CONSTRAINT users_email_key;
CREATE UNIQUE INDEX users_verified_email_key ON users(email) WHERE email_verified_at IS NOT NULL;
CREATE INDEX users_email_idx ON users(email);

-- Single-use verification tokens; only the SHA-256 of a token is stored.
-- The token is bound to the email it was sent to, so changing the email
-- invalidates links sent to the old one.
CREATE TABLE email_verifications (
    token_hash BYTEA PRIMARY KEY,
    user_id    BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    email      CITEXT NOT NULL,
    expires_at TIMESTAMPTZ NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX email_verifications_user_idx ON email_verifications(user_id, created_at DESC);
CREATE INDEX email_verifications_expires_idx ON email_verifications(expires_at);
