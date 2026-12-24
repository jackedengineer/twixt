-- name: LockDomainByName :one
SELECT * FROM domains WHERE project_id = $1 AND mode = $2 AND name = $3 FOR UPDATE;

-- name: CountDomains :one
SELECT count(*) FROM domains WHERE project_id = $1 AND mode = $2;

-- name: CreateDomain :one
-- Returns no row when the name is already claimed, here or elsewhere.
INSERT INTO domains (id, project_id, mode, name, status)
VALUES ($1, $2, $3, $4, 'pending')
ON CONFLICT DO NOTHING
RETURNING *;

-- name: RestartDomain :one
-- Starts a failed domain again. Fails with a unique violation when another
-- project has claimed the name since.
UPDATE domains SET status = 'pending', verified_at = NULL, checked_at = now(), updated_at = now()
WHERE id = $1 AND status = 'failed'
RETURNING *;

-- name: SetDomainRecords :one
UPDATE domains SET dns_records = $2, updated_at = now() WHERE id = $1 RETURNING *;

-- name: GetDomain :one
SELECT * FROM domains WHERE id = $1 AND project_id = $2 AND mode = $3;

-- name: ListDomains :many
SELECT * FROM domains WHERE project_id = $1 AND mode = $2 ORDER BY created_at DESC, id DESC;

-- name: DeleteDomain :one
DELETE FROM domains WHERE id = $1 AND project_id = $2 AND mode = $3 RETURNING *;

-- name: SetDomainStatus :one
-- Moves a domain from one status to another. Returns no row if it was no
-- longer in the status the caller saw, so one change is recorded once.
UPDATE domains
SET status = @status,
    verified_at = CASE WHEN @status::text = 'verified' THEN now() ELSE NULL END,
    checked_at = now(), updated_at = now()
WHERE id = @id AND status = @was
RETURNING *;

-- name: TouchDomainChecked :exec
UPDATE domains SET checked_at = now() WHERE id = $1;

-- name: ClaimDomainsToCheck :many
-- Live domains due a look: pending ones every minute, verified ones daily
-- in case their records were removed. Moving checked_at on is the claim.
UPDATE domains SET checked_at = now()
WHERE id IN (
    SELECT d.id FROM domains d
    WHERE d.mode = 'live'
      AND ((d.status = 'pending' AND d.checked_at < now() - interval '1 minute')
        OR (d.status = 'verified' AND d.checked_at < now() - interval '1 day'))
    ORDER BY d.checked_at
    LIMIT sqlc.arg('batch')
    FOR UPDATE SKIP LOCKED
)
RETURNING *;

-- name: HasVerifiedLiveDomain :one
SELECT EXISTS (
    SELECT 1 FROM domains
    WHERE project_id = $1 AND mode = 'live' AND status = 'verified' AND name = ANY(@names::text[])
);
