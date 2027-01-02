-- name: ClaimIdempotencyKey :one
-- Claims a key for the current request in one statement. A row is returned
-- only when this request now owns the key: it is new, the previous use has
-- expired, or an identical request was abandoned mid-flight (its process
-- died; handlers are transactional, so nothing was applied).
INSERT INTO idempotency_keys (project_id, mode, key, request_hash, state, expires_at)
VALUES (@project_id, @mode, @key, @request_hash, 'in_progress', now() + @ttl::interval)
ON CONFLICT (project_id, mode, key) DO UPDATE
SET request_hash    = EXCLUDED.request_hash,
    state           = 'in_progress',
    locked_at       = now(),
    response_status = NULL,
    response_body   = NULL,
    created_at      = now(),
    expires_at      = EXCLUDED.expires_at
WHERE idempotency_keys.expires_at < now()
   OR (idempotency_keys.state = 'in_progress'
       AND idempotency_keys.request_hash = EXCLUDED.request_hash
       AND idempotency_keys.locked_at < now() - @stale_after::interval)
RETURNING locked_at;

-- name: GetIdempotencyKey :one
SELECT request_hash, state, response_status, response_body
FROM idempotency_keys
WHERE project_id = $1 AND mode = $2 AND key = $3;

-- name: CompleteIdempotencyKey :exec
-- locked_at guards against finishing a claim that was since taken over.
UPDATE idempotency_keys
SET state = 'completed', response_status = @response_status, response_body = @response_body
WHERE project_id = @project_id AND mode = @mode AND key = @key
  AND state = 'in_progress' AND locked_at = @locked_at;

-- name: ReleaseIdempotencyKey :exec
-- Used when the request failed on our side, so the client may retry it.
DELETE FROM idempotency_keys
WHERE project_id = @project_id AND mode = @mode AND key = @key
  AND state = 'in_progress' AND locked_at = @locked_at;

-- name: DeleteExpiredIdempotencyKeys :execrows
-- A batch at a time: one statement for months of keys would hold its locks
-- until it was stopped for running too long. A key a request is taking
-- over at this moment is left for the next round.
DELETE FROM idempotency_keys
WHERE (project_id, mode, key) IN (
    SELECT k.project_id, k.mode, k.key FROM idempotency_keys k
    WHERE k.expires_at < now()
    ORDER BY k.expires_at
    LIMIT @batch
    FOR UPDATE SKIP LOCKED);
