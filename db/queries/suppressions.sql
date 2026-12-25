-- name: CreateSuppression :one
-- Returns no row when the address is already suppressed.
INSERT INTO suppressions (id, project_id, mode, address, reason, email_id, verification_id)
VALUES ($1, $2, $3, $4, $5, $6, $7)
ON CONFLICT (project_id, mode, address) DO NOTHING
RETURNING *;

-- name: GetSuppressionByAddress :one
SELECT * FROM suppressions WHERE project_id = $1 AND mode = $2 AND address = $3;

-- name: GetSuppression :one
SELECT * FROM suppressions WHERE id = $1 AND project_id = $2 AND mode = $3;

-- name: DeleteSuppression :execrows
DELETE FROM suppressions WHERE id = $1 AND project_id = $2 AND mode = $3;

-- name: ListSuppressions :many
SELECT * FROM suppressions
WHERE project_id = @project_id AND mode = @mode
  AND (sqlc.narg('address')::text IS NULL OR address = sqlc.narg('address'))
  AND (sqlc.narg('after_created_at')::timestamptz IS NULL
       OR (created_at, id) < (sqlc.narg('after_created_at')::timestamptz, sqlc.narg('after_id')::text))
ORDER BY created_at DESC, id DESC
LIMIT @row_limit;

-- name: SuppressedAmong :many
-- Which of these addresses the project must not email.
SELECT address FROM suppressions
WHERE project_id = $1 AND mode = $2 AND address = ANY(@addresses::text[]);
