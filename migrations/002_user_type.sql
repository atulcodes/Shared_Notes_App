-- Role-based access control: every user has a type. Permissions per type are
-- defined in code (internal/rbac). To add a type, add a migration that
-- replaces this CHECK constraint.
ALTER TABLE users
    ADD COLUMN user_type TEXT NOT NULL DEFAULT 'std'
    CONSTRAINT users_user_type_check CHECK (user_type IN ('admin', 'std', 'premium'));

CREATE INDEX users_user_type_idx ON users(user_type) WHERE user_type <> 'std';
