-- name: StartOAuthAuthorization :one
INSERT INTO oauth_authorizations (
    id, state_hash, verifier, provider, redirect_to, user_id, expires_at, collector_hash, app_port
)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
RETURNING *;

-- Taking the authorization consumes it: the row is deleted as it is read, so a
-- state value cannot be presented twice even if two callbacks arrive at once.
--
-- One begun in a browser is taken only with what that browser holds, and is
-- left as it is for anybody else. One begun by an installed application comes
-- back in a browser that holds nothing; what comes of it goes to that
-- application's port, and is collected with the application's own secret.
-- name: TakeOAuthAuthorization :one
DELETE FROM oauth_authorizations
WHERE state_hash = $1 AND expires_at > NOW()
  AND (app_port IS NOT NULL OR collector_hash = ANY(sqlc.arg(held)::bytea[]))
RETURNING *;

-- name: DeleteExpiredOAuthAuthorizations :execrows
DELETE FROM oauth_authorizations WHERE expires_at <= NOW();

-- name: CreateOAuthCredential :one
INSERT INTO credentials (
    id, user_id, kind, label, external_id, provider,
    external_email, external_email_verified
)
VALUES ($1, $2, 'oauth2', $3, $4, $5, $6, $7)
RETURNING *;

-- name: GetOAuthCredential :one
SELECT * FROM credentials
WHERE kind = 'oauth2' AND provider = $1 AND external_id = $2;

-- name: ListOAuthCredentialsForUser :many
SELECT * FROM credentials
WHERE user_id = $1 AND kind = 'oauth2'
ORDER BY created_at;

-- The provider's claim about the account may change between sign-ins, so it is
-- refreshed rather than left at whatever it was the first time.
-- name: UpdateOAuthCredentialEmail :exec
UPDATE credentials
SET external_email = $2, external_email_verified = $3, last_used_at = NOW()
WHERE id = $1 AND kind = 'oauth2';

-- name: ParkOAuthOutcome :one
INSERT INTO oauth_outcomes (id, handle_hash, status, detail, expires_at, collector_hash)
VALUES ($1, $2, $3, $4, $5, $6)
RETURNING *;

-- Collected once: the row is deleted as it is read, so a handle presented twice
-- yields nothing the second time. And only by whoever began the sign-in: for
-- anybody else there is nothing here, and the row stays.
-- name: CollectOAuthOutcome :one
DELETE FROM oauth_outcomes
WHERE handle_hash = $1 AND expires_at > NOW()
  AND collector_hash = ANY(sqlc.arg(held)::bytea[])
RETURNING *;

-- name: DeleteExpiredOAuthOutcomes :execrows
DELETE FROM oauth_outcomes WHERE expires_at <= NOW();
