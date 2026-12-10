-- Account activation and view-only sharing.
--
-- 1. An account is active once its email is verified (email_verified_at).
--    Sessions of accounts that aren't active are revoked; those users
--    activate from the sign-in screen and sign in again.
-- 2. note_access gains a 'viewer' role: viewers can open a note and watch
--    it live but not change it. Existing shares stay 'editor'.

DELETE FROM sessions
WHERE user_id IN (SELECT id FROM users WHERE email_verified_at IS NULL);

-- Finds stale unactivated accounts for the hourly cleanup.
CREATE INDEX users_unactivated_idx ON users(created_at) WHERE email_verified_at IS NULL;

ALTER TABLE note_access DROP CONSTRAINT note_access_role_check;
ALTER TABLE note_access ADD CONSTRAINT note_access_role_check
    CHECK (role IN ('owner', 'editor', 'viewer'));
