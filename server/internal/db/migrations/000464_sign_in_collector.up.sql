/*
Who may finish a sign-in through a provider: whoever began it.

Whoever begins one keeps a secret for it. A browser is given one in a cookie,
and an installed application makes its own and sends the SHA-256 of it. That
hash goes with the sign-in from its beginning to its end, and only somebody who
holds the secret may collect what came of it.

What is in progress has no such hash, so it is removed, and whoever is in the
middle of a sign-in begins again.
*/
DELETE FROM oauth_authorizations;
DELETE FROM oauth_outcomes;

DROP INDEX oauth_outcomes_state_hash_idx;
ALTER TABLE oauth_outcomes
  DROP COLUMN state_hash,
  ADD COLUMN collector_hash BYTEA NOT NULL;

/*
The port an installed application listens at on the person's own machine, where
the browser is sent once the provider has answered. Null for a sign-in begun in
a browser, which comes back to this server instead.
*/
ALTER TABLE oauth_authorizations
  ADD COLUMN collector_hash BYTEA NOT NULL,
  ADD COLUMN app_port       INTEGER,
  ADD CONSTRAINT oauth_authorizations_app_port CHECK (app_port BETWEEN 1024 AND 65535);
