-- name: UpsertTenant :one
INSERT INTO tenants (id, name)
VALUES ($1, $2)
ON CONFLICT(name) DO UPDATE SET name = excluded.name
RETURNING id;

-- name: CreateUser :one
INSERT INTO users (
    id,
    workspace_id,
    oauth_provider,
    oauth_subject,
    display_name
) VALUES ($1, $2, $3, $4, $5)
RETURNING id;

-- name: GetUserByID :one
SELECT * FROM users
WHERE id = $1 LIMIT 1;

-- name: GetUserByOAuth :one
SELECT * FROM users
WHERE oauth_provider = $1 AND oauth_subject = $2
LIMIT 1;

-- name: UpsertUserByOAuth :one
-- Creates or updates user on OAuth login. workspace_id is only used on INSERT (ignored on conflict).
INSERT INTO users (
    id,
    workspace_id,
    oauth_provider,
    oauth_subject,
    display_name,
    email,
    avatar_url,
    last_login_at
) VALUES ($1, $2, $3, $4, $5, $6, $7, NOW())
ON CONFLICT(oauth_provider, oauth_subject) DO UPDATE SET
    display_name  = COALESCE(excluded.display_name, users.display_name),
    email         = COALESCE(excluded.email, users.email),
    avatar_url    = COALESCE(excluded.avatar_url, users.avatar_url),
    last_login_at = NOW(),
    updated_at    = NOW()
RETURNING id;

-- name: UpdateUserDisplayName :exec
UPDATE users
SET display_name = $1
WHERE id = $2;

-- name: UpdateUserLastLogin :exec
UPDATE users
SET last_login_at = NOW()
WHERE id = $1;

-- name: ListUsersByWorkspace :many
SELECT * FROM users
WHERE workspace_id = $1
ORDER BY created_at DESC;

-- name: GetWorkspaceTenantID :one
SELECT tenant_id FROM workspaces WHERE id = $1 LIMIT 1;

-- name: UpsertDefaultWorkspace :one
INSERT INTO workspaces (id, tenant_id, name) VALUES ($1, $2, 'default')
ON CONFLICT(tenant_id, name) DO UPDATE SET name = excluded.name
RETURNING id;

-- name: DeleteUser :exec
DELETE FROM users WHERE id = $1;
