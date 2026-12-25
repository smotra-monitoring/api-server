-- name: CreateTopology :one
INSERT INTO topologies (id, workspace_id, name, type, enabled)
VALUES ($1, $2, $3, $4, $5)
RETURNING id;

-- name: GetTopology :one
SELECT id, workspace_id, name, type, enabled, updated_at, created_at
FROM topologies
WHERE id = $1
LIMIT 1;

-- name: ListTopologiesByWorkspace :many
SELECT id, workspace_id, name, type, enabled, updated_at, created_at
FROM topologies
WHERE workspace_id = $1
ORDER BY created_at DESC;

-- name: UpdateTopology :exec
UPDATE topologies
SET name = $1, type = $2, enabled = $3
WHERE id = $4;

-- name: DeleteTopology :exec
DELETE FROM topologies WHERE id = $1;

-- name: AddTopologyMember :exec
INSERT INTO topology_members (topology_id, tag_id, role)
VALUES ($1, $2, $3);

-- name: RemoveTopologyMember :exec
DELETE FROM topology_members
WHERE topology_id = $1 AND tag_id = $2 AND role = $3;

-- name: ListTopologyMembers :many
SELECT tm.topology_id, tm.tag_id, tm.role, t.name AS tag_name
FROM topology_members tm
JOIN tags t ON t.id = tm.tag_id
WHERE tm.topology_id = $1
ORDER BY tm.role, t.name;
