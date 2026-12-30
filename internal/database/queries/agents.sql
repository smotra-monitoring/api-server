-- name: GetAgentConfigurationBase :one
SELECT id, workspace_id, config_version_desired, name, base_config FROM agents WHERE id = $1
LIMIT 1;

-- name: CreateAgent :one
INSERT INTO agents (id, workspace_id, name, api_key_hash, base_config) VALUES
($1, $2, $3, $4, $5)
RETURNING id;

-- name: CreateAgentFromClaim :one
-- Creates an agent after successful claim
-- name param should be initialized from agent_claims.hostname
INSERT INTO agents (
    id,
    workspace_id,
    name,
    api_key_hash,
    base_config,
    agent_version,
    ip_addresses_json
) VALUES ($1, $2, $3, $4, $5, $6, $7)
RETURNING id;

-- name: GetAgentTags :many
SELECT t.name FROM agent_tags agt
JOIN tags t ON agt.tag_id = t.id
WHERE agt.agent_id = $1 AND t.scope IN ('agent', 'global');

-- name: UpdateAgentConfiguration :exec
UPDATE agents
SET config_version_desired = $1, base_config = $2
WHERE id = $3;

-- name: GetEndpointTags :many
SELECT t.name FROM endpoint_tags et
JOIN tags t ON et.tag_id = t.id
WHERE et.endpoint_id = $1 AND t.scope IN ('endpoint', 'global');

-- name: VerifyAgentAPIKey :one
SELECT id, api_key_hash FROM agents WHERE id = $1;

-- name: UpdateAgentLastSeen :exec
UPDATE agents SET last_seen_at = $1 WHERE id = $2;

-- name: UpdateAgentHeartbeatState :one
-- Records heartbeat time plus the agent-reported versions in one statement.
-- An empty reported agent_version keeps the stored value.
-- Returns the server-side desired config version so the heartbeat can answer with it.
UPDATE agents
SET last_seen_at = sqlc.arg(last_seen_at),
    agent_version = COALESCE(NULLIF(sqlc.arg(agent_version)::text, ''), agent_version),
    config_version_current = sqlc.arg(config_version_current)
WHERE id = sqlc.arg(id)
RETURNING config_version_desired;

-- name: UpdateAgentLastResultSubmittedAt :exec
UPDATE agents SET last_result_submitted_at = $1 WHERE id = $2;

-- name: ListAgentsByWorkspace :many
-- Returns paginated agents belonging to a workspace.
SELECT a.id, a.workspace_id, a.name, a.config_version_desired, a.config_version_current, a.agent_version,
       a.ip_addresses_json, a.last_seen_at, a.last_result_submitted_at,
       a.updated_at, a.created_at
FROM agents a
WHERE a.workspace_id = $1
ORDER BY a.created_at DESC
LIMIT sqlc.arg(page_limit)::bigint OFFSET sqlc.arg(page_offset)::bigint;

-- name: CountAgents :one
-- Returns total count of registered agents across all workspaces.
SELECT COUNT(*) FROM agents;

-- name: CountAgentsByWorkspace :one
-- Returns total count of agents belonging to a workspace.
SELECT COUNT(*) FROM agents
WHERE workspace_id = $1;

-- name: GetAgentByID :one
-- Returns all non-sensitive fields for a single agent by ID.
SELECT a.id, a.workspace_id, a.name, a.config_version_desired, a.config_version_current, a.agent_version,
       a.ip_addresses_json, a.last_seen_at, a.last_result_submitted_at,
       a.updated_at, a.created_at
FROM agents a
WHERE a.id = $1
LIMIT 1;

-- name: DeleteAgent :execrows
-- Permanently removes an agent; tags, check results and vitals cascade, linked endpoints are unlinked.
DELETE FROM agents WHERE id = $1;
