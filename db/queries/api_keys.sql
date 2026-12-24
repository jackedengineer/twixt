-- name: CreateAPIKey :one
INSERT INTO api_keys (id, project_id, name, mode, key_hash, last_four)
VALUES ($1, $2, $3, $4, $5, $6)
RETURNING id, project_id, name, mode, last_four, created_at;

-- name: GetAPIKeyByHash :one
SELECT k.id,
       k.project_id,
       p.organization_id,
       k.mode,
       k.revoked_at,
       k.last_used_at
FROM api_keys k
JOIN projects p ON p.id = k.project_id
WHERE k.key_hash = $1;

-- name: TouchAPIKey :exec
-- Records use at most once a minute per key so authentication does not turn
-- every request into a write.
UPDATE api_keys
SET last_used_at = now()
WHERE id = $1
  AND (last_used_at IS NULL OR last_used_at < now() - interval '1 minute');

-- name: RevokeAPIKey :execrows
UPDATE api_keys
SET revoked_at = now()
WHERE id = $1
  AND project_id = $2
  AND revoked_at IS NULL;

-- name: ListAPIKeys :many
SELECT id, project_id, name, mode, last_four, created_at, last_used_at, revoked_at
FROM api_keys
WHERE project_id = $1 AND mode = $2
ORDER BY created_at DESC, id DESC;

-- name: CountActiveAPIKeys :one
SELECT count(*) FROM api_keys WHERE project_id = $1 AND mode = $2 AND revoked_at IS NULL;

-- name: RevokeProjectAPIKey :one
-- Revoking twice keeps the first revocation time.
UPDATE api_keys
SET revoked_at = COALESCE(revoked_at, now())
WHERE id = $1 AND project_id = $2 AND mode = $3
RETURNING id, project_id, name, mode, last_four, created_at, last_used_at, revoked_at;
