-- name: CreateEvent :exec
-- The sequence is the object's next number. Callers hold the object's row
-- lock, or create the object in the same transaction, so it cannot collide;
-- the unique constraint turns any mistake into an error instead of a gap.
INSERT INTO events (id, project_id, mode, type, object_type, object_id, sequence, data)
VALUES (
    @id, @project_id, @mode, @type, @object_type, @object_id,
    (SELECT COALESCE(MAX(e.sequence), 0) + 1 FROM events e WHERE e.object_id = @object_id),
    @data
);

-- name: GetEvent :one
SELECT * FROM events WHERE id = $1 AND project_id = $2 AND mode = $3;

-- name: ListEvents :many
SELECT * FROM events
WHERE project_id = @project_id AND mode = @mode
  AND (sqlc.narg('type')::text IS NULL OR type = sqlc.narg('type'))
  AND (sqlc.narg('object_id')::text IS NULL OR object_id = sqlc.narg('object_id'))
  AND (sqlc.narg('after_created_at')::timestamptz IS NULL
       OR (created_at, id) < (sqlc.narg('after_created_at')::timestamptz, sqlc.narg('after_id')::text))
ORDER BY created_at DESC, id DESC
LIMIT @row_limit;

-- name: ClaimUndispatchedEvents :many
-- SKIP LOCKED lets several workers dispatch at once without blocking or
-- double-handling.
SELECT * FROM events
WHERE dispatched_at IS NULL
ORDER BY seq
LIMIT $1
FOR UPDATE SKIP LOCKED;

-- name: MarkEventDispatched :exec
UPDATE events SET dispatched_at = now() WHERE id = $1;
