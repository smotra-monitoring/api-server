-- name: CreateAgentClaim :one
INSERT INTO agent_claims (
    id,
    claim_token_hash,
    hostname,
    agent_version,
    claim_token_expires_at
) VALUES ($1, $2, $3, $4, $5)
RETURNING id;

-- name: UpsertAgentClaim :one
INSERT INTO agent_claims (
    id,
    claim_token_hash,
    hostname,
    agent_version,
    ip_addresses_json,
    claim_token_expires_at,
    last_seen_at
) VALUES ($1, $2, $3, $4, $5, $6, NOW())
ON CONFLICT(id) DO UPDATE SET
    last_seen_at = NOW(),
    hostname = COALESCE(excluded.hostname, agent_claims.hostname),
    agent_version = COALESCE(excluded.agent_version, agent_claims.agent_version),
    ip_addresses_json = COALESCE(excluded.ip_addresses_json, agent_claims.ip_addresses_json)
WHERE agent_claims.claimed_at IS NULL  -- Only update if not yet claimed
RETURNING id;

-- name: GetAgentClaim :one
SELECT * FROM agent_claims
WHERE id = $1 LIMIT 1;

-- name: IncrementAgentClaimPollCount :exec
UPDATE agent_claims
SET poll_count = poll_count + 1
WHERE id = $1;

-- name: GetAgentClaimForClaiming :one
-- Used when user attempts to claim an agent
SELECT * FROM agent_claims
WHERE id = $1
  AND claim_token_hash = $2
  AND claim_token_expires_at > NOW()
  AND claimed_at IS NULL
LIMIT 1;

-- name: MarkAgentClaimClaimed :exec
UPDATE agent_claims
SET claimed_at = NOW(),
    claimed_by_user_id = $1,
    api_key_plaintext = $2
WHERE id = $3;

-- name: MarkAgentClaimAPIKeyDelivered :exec
UPDATE agent_claims
SET api_key_delivered = TRUE,
    api_key_plaintext = NULL  -- Clear plaintext key after delivery
WHERE id = $1;

-- name: GetPendingAPIKeyDelivery :one
-- Agent polls this to get API key after being claimed
SELECT
    ac.id,
    ac.claimed_at,
    ac.api_key_plaintext
FROM agent_claims ac
WHERE ac.id = $1
  AND ac.claimed_at IS NOT NULL
  AND NOT ac.api_key_delivered
  AND ac.api_key_plaintext IS NOT NULL
LIMIT 1;

-- name: CleanupExpiredClaims :exec
DELETE FROM agent_claims
WHERE claim_token_expires_at < NOW();

-- name: CleanupDeliveredClaims :exec
DELETE FROM agent_claims
WHERE claimed_at IS NOT NULL
  AND api_key_delivered
  AND claimed_at < NOW() - INTERVAL '1 hour'; -- Keep for 1 hour after delivery

-- name: ListUnclaimedAgents :many
SELECT * FROM agent_claims
WHERE claimed_at IS NULL
  AND claim_token_expires_at > NOW()
ORDER BY created_at DESC;

-- name: ListPendingDeliveries :many
SELECT * FROM agent_claims
WHERE claimed_at IS NOT NULL
  AND NOT api_key_delivered
ORDER BY claimed_at ASC;
