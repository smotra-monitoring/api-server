---
applyTo: "internal/database/**,data/db/**,data/prod/**"
---

# Database Guidelines

## Database Backends

- PostgreSQL + TimescaleDB is the only supported backend (production, development and tests); SQLite is not supported
- Write queries in PostgreSQL syntax (`$1` placeholders, `NOW()`, native `BOOLEAN`)
- Database access must be implemented via **interface abstractions** to allow easy swapping of backends
- Schema managed using `golang-migrate` (`migrate` CLI); run via `just init-db`

## UUIDv7 Requirement

All primary key `id` fields **must use UUIDv7** format:
- UUIDv7 is time-ordered → better B-tree index efficiency, less fragmentation
- Applies to all entities: tenants, agents, workspaces, endpoints, users, checks, etc.
- SQL migrations: `TEXT` columns holding the UUIDv7 string
- Application code: use UUIDv7 libraries/functions when generating IDs

## Database Schema Overview

Multi-tenant hierarchical structure:

1. **Tenants** — top-level organizational units; each has multiple workspaces; identified by UUIDv7
2. **Workspaces** — logical groupings within a tenant; namespace separation for agents and tags
3. **Agents** — deployed on hosts; belongs to a workspace; config stored as JSON blob; authenticated via SHA-256 hashed API key; version-tracked
4. **Endpoints** — target addresses monitored by agents; belongs to an agent; can be enabled/disabled; supports port; multi-tag
5. **Tags** — metadata labels; belongs to a workspace; scope: `agent`, `endpoint`, or `global`; can be assigned to agents and/or endpoints

### Automatic Versioning (DB Triggers)

- Agent version bumps on configuration changes
- Endpoint changes ripple up to agent version
- Tag changes propagate based on scope
- Timestamps automatically updated via triggers

## sqlc — All Database Access

**All database interactions must use sqlc-generated code. Direct SQL queries in application code are prohibited.**

- **Config file**: `./data/db/prod/sqlc/sqlc.yaml` (engine `postgresql`, schema from `data/db/prod/migrations`)
- **Generated package**: `internal/database/queries`
- **Generation command**: `just generate-sqlc`

### Query File Organization

Files in `internal/database/queries/` organized by entity:
- `agents.sql` — queries for agents table
- `users.sql` — queries for users table
- `checks.sql` — queries for checks table
- etc. (one file per primary entity)

### Development Workflow

1. Create or modify SQL queries in the entity file (e.g., `internal/database/queries/agents.sql`)
2. Run `just generate-sqlc` to regenerate Go code
3. Import and use generated code from `internal/database/queries`
4. **Never write raw SQL queries directly in Go code**

## Migration Files

- Single set of migrations: `data/db/prod/migrations/` (e.g., `0001_schema.up.sql`), used by sqlc, `just init-db` and tests
