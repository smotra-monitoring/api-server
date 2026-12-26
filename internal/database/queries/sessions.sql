-- name: CreateSession :one
INSERT INTO sessions (
    id,
    user_id,
    token_hash,
    sliding_expires_at,
    expires_at,
    oauth2_provider,
    oauth2_access_token,
    oauth2_refresh_token,
    oauth2_token_expiry,
    oauth2_id_token,
    oauth2_scope,
    oauth2_token_type,
    ip_address,
    user_agent
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14)
RETURNING *;

-- name: GetSessionByTokenHash :one
-- Returns a valid, non-revoked, non-expired session by token hash.
-- Does NOT filter on oauth2_token_expiry; middleware handles transparent IDP refresh.
SELECT * FROM sessions
WHERE token_hash = $1
  AND NOT revoked
  AND sliding_expires_at > NOW()
  AND expires_at > NOW()
LIMIT 1;

-- name: GetSessionByID :one
SELECT * FROM sessions
WHERE id = $1
LIMIT 1;

-- name: UpdateSessionLastUsed :exec
UPDATE sessions
SET last_used_at = NOW()
WHERE id = $1;

-- name: RevokeSession :exec
UPDATE sessions
SET revoked = TRUE
WHERE id = $1;

-- name: ListActiveSessionsByUserID :many
SELECT * FROM sessions
WHERE user_id = $1
  AND NOT revoked
  AND sliding_expires_at > NOW()
  AND expires_at > NOW()
ORDER BY last_used_at DESC;

-- name: RevokeSessionByIDForUser :execrows
-- Ownership is enforced in the WHERE clause; returns 0 rows if not owned or already revoked.
UPDATE sessions
SET revoked = TRUE
WHERE id = $1
  AND user_id = $2
  AND NOT revoked;

-- name: RevokeOtherSessionsForUser :execrows
UPDATE sessions
SET revoked = TRUE
WHERE user_id = $1
  AND id <> $2
  AND NOT revoked;

-- name: UpdateSessionOAuth2Tokens :exec
-- Updates IDP tokens after a transparent refresh.
-- Slides sliding_expires_at forward by 7 days, capped at expires_at (hard cap).
UPDATE sessions
SET oauth2_access_token          = $1,
    oauth2_refresh_token         = $2,
    oauth2_token_expiry          = $3,
    oauth2_id_token              = $4,
    oauth2_token_refresh_count   = oauth2_token_refresh_count + 1,
    oauth2_token_refresh_last_at = NOW(),
    sliding_expires_at           = LEAST(NOW() + INTERVAL '7 days', expires_at)
WHERE id = $5;
