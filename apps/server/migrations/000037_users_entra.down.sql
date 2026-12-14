DELETE FROM users WHERE github_id IS NULL OR github_login IS NULL;
ALTER TABLE users DROP CONSTRAINT users_identity_present;
ALTER TABLE users DROP COLUMN entra_oid;
ALTER TABLE users ALTER COLUMN github_login SET NOT NULL;
ALTER TABLE users ALTER COLUMN github_id SET NOT NULL;
