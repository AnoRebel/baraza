DELETE FROM oauth_authorizations;
DELETE FROM oauth_outcomes;

ALTER TABLE oauth_authorizations
  DROP COLUMN IF EXISTS app_port,
  DROP COLUMN IF EXISTS collector_hash;

ALTER TABLE oauth_outcomes
  DROP COLUMN IF EXISTS collector_hash,
  ADD COLUMN state_hash BYTEA;

CREATE UNIQUE INDEX oauth_outcomes_state_hash_idx
  ON oauth_outcomes (state_hash)
  WHERE state_hash IS NOT NULL;
