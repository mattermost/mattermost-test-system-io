ALTER TABLE users ADD COLUMN entra_oid uuid UNIQUE;
ALTER TABLE users ALTER COLUMN github_id DROP NOT NULL;
ALTER TABLE users ALTER COLUMN github_login DROP NOT NULL;
ALTER TABLE users ADD CONSTRAINT users_identity_present CHECK (github_id IS NOT NULL OR entra_oid IS NOT NULL);
