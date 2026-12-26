-- name: GetEndpointByIDAndAgentID :one
-- Validates that an agent is permitted to submit check results for a given endpoint.
-- Permission is granted when the endpoint and the agent share a common active topology
-- where the endpoint carries the 'target' role and the agent carries the 'monitor' role.
SELECT e.id FROM endpoints e
WHERE e.id = $1
  AND e.enabled
  AND EXISTS (
    SELECT 1
    FROM topology_members tm_t
    JOIN endpoint_tags et      ON et.tag_id = tm_t.tag_id AND et.endpoint_id = e.id
    JOIN topologies t          ON t.id = tm_t.topology_id AND t.enabled
    JOIN topology_members tm_m ON tm_m.topology_id = t.id AND tm_m.role = 'monitor'
    JOIN agent_tags agt        ON agt.tag_id = tm_m.tag_id AND agt.agent_id = $2
    WHERE tm_t.role = 'target'
  )
LIMIT 1;

-- name: CreateEndpoint :one
-- Creates a standalone (non-agent) endpoint in a workspace.
INSERT INTO endpoints (id, workspace_id, address, port, enabled)
VALUES ($1, $2, $3, $4, $5)
RETURNING id;

-- name: CreateAgentEndpoint :one
-- Creates an endpoint that represents one of our own agents (auto-registered on claim).
INSERT INTO endpoints (id, workspace_id, address, is_agent, linked_agent_id)
VALUES ($1, $2, $3, TRUE, $4)
RETURNING id;

-- name: GetEndpointsForAgent :many
-- Resolves the full set of endpoints an agent should monitor based on active topology memberships.
-- An endpoint is included when:
--   1. It is in the same workspace as the agent (workspace guard).
--   2. One of its tags appears in topology_members with role='target'.
--   3. The same topology has a member with role='monitor' whose tag is assigned to the agent.
--   4. That topology is enabled.
--   5. The endpoint is not the agent's own self-registered endpoint (prevents self-monitoring).
SELECT DISTINCT e.id, e.address, e.port, e.enabled
FROM endpoints e
JOIN endpoint_tags   et    ON et.endpoint_id = e.id
JOIN topology_members tm_t ON tm_t.tag_id = et.tag_id AND tm_t.role = 'target'
JOIN topologies      t     ON t.id = tm_t.topology_id AND t.enabled
JOIN topology_members tm_m ON t.id = tm_m.topology_id AND tm_m.role = 'monitor'
JOIN agent_tags      agt   ON tm_m.tag_id = agt.tag_id AND agt.agent_id = sqlc.arg(agent_id)
WHERE e.enabled
  AND e.workspace_id = (SELECT workspace_id FROM agents WHERE id = sqlc.arg(agent_id))
  AND NOT (e.is_agent AND e.linked_agent_id = sqlc.arg(agent_id));

-- name: ListEndpointsByWorkspace :many
SELECT id, workspace_id, address, port, enabled, is_agent, linked_agent_id, updated_at, created_at
FROM endpoints
WHERE workspace_id = $1
ORDER BY created_at DESC;

-- name: UpdateEndpoint :exec
UPDATE endpoints
SET address = $1, port = $2, enabled = $3
WHERE id = $4;

-- name: DeleteEndpoint :exec
DELETE FROM endpoints WHERE id = $1;
