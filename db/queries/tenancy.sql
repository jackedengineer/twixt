-- name: CreateOrganization :one
INSERT INTO organizations (id, name)
VALUES ($1, $2)
RETURNING *;

-- name: CreateProject :one
INSERT INTO projects (id, organization_id, name)
VALUES ($1, $2, $3)
RETURNING *;

-- name: LockProjectForSending :one
-- Locks the project row so two live sends cannot both pass the daily spend
-- check with the same remaining allowance.
SELECT live_enabled_at, daily_spend_cap_micros FROM projects WHERE id = $1 FOR UPDATE;

-- name: GetProjectSending :one
SELECT live_enabled_at, daily_spend_cap_micros FROM projects WHERE id = $1;

-- name: EnableProjectLive :execrows
UPDATE projects SET live_enabled_at = coalesce(live_enabled_at, now()) WHERE id = $1;

-- name: DisableProjectLive :execrows
-- Suspends live sending. Work already queued is still sent: its cost was
-- held when it was accepted.
UPDATE projects SET live_enabled_at = NULL WHERE id = $1;
