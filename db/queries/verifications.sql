-- name: GetProjectAllowedCountries :one
SELECT allowed_countries FROM projects WHERE id = $1;

-- name: ExpireDueVerifications :many
-- Run at the start of every operation, so no code path has to remember
-- that a pending verification may have run out of time.
UPDATE verifications
SET status = 'expired', reason = 'ttl_elapsed', updated_at = now()
WHERE project_id = $1 AND mode = $2 AND status = 'pending' AND expires_at <= now()
RETURNING *;

-- name: ExpireAllDueVerifications :many
-- The worker's sweep across every tenant, so a verification nobody looks at
-- again still expires and still announces it.
UPDATE verifications
SET status = 'expired', reason = 'ttl_elapsed', updated_at = now()
WHERE id IN (
    SELECT v.id FROM verifications v
    WHERE v.status = 'pending' AND v.expires_at <= now()
    ORDER BY v.expires_at
    LIMIT $1
    FOR UPDATE SKIP LOCKED
)
RETURNING *;

-- name: CreateVerification :one
-- Returns no row when the recipient already has a pending verification.
INSERT INTO verifications (
    id, project_id, mode, status, reason, to_phone, to_email, recipient_key,
    channels, code_length, metadata, expires_at
) VALUES (
    @id, @project_id, @mode, @status, @reason, @to_phone, @to_email, @recipient_key,
    @channels, @code_length, @metadata, now() + @expires_in::interval
)
ON CONFLICT (project_id, mode, recipient_key) WHERE status = 'pending' DO NOTHING
RETURNING *;

-- name: GetPendingVerificationForRecipient :one
SELECT * FROM verifications
WHERE project_id = $1 AND mode = $2 AND recipient_key = $3 AND status = 'pending'
FOR UPDATE;

-- name: GetVerification :one
SELECT * FROM verifications WHERE id = $1 AND project_id = $2 AND mode = $3;

-- name: GetVerificationForUpdate :one
SELECT * FROM verifications WHERE id = $1 AND project_id = $2 AND mode = $3 FOR UPDATE;

-- name: ListVerifications :many
SELECT * FROM verifications
WHERE project_id = @project_id AND mode = @mode
  AND (sqlc.narg('status')::text IS NULL OR status = sqlc.narg('status'))
  AND (sqlc.narg('after_created_at')::timestamptz IS NULL
       OR (created_at, id) < (sqlc.narg('after_created_at')::timestamptz, sqlc.narg('after_id')::text))
ORDER BY created_at DESC, id DESC
LIMIT @row_limit;

-- name: RecordVerificationSends :one
UPDATE verifications
SET send_count = send_count + @sends, last_sent_at = clock_timestamp(), updated_at = now()
WHERE id = @id
RETURNING *;

-- name: RecordFailedVerificationCheck :one
UPDATE verifications
SET failed_checks = failed_checks + 1,
    status = CASE WHEN failed_checks + 1 >= @max_checks::integer THEN 'failed' ELSE status END,
    reason = CASE WHEN failed_checks + 1 >= @max_checks::integer THEN 'attempts_exhausted' ELSE reason END,
    updated_at = now()
WHERE id = @id AND status = 'pending'
RETURNING *;

-- name: MarkVerificationVerified :one
UPDATE verifications
SET status = 'verified', reason = NULL, verified_address = @verified_address,
    verified_channel = @verified_channel, verified_at = now(), updated_at = now()
WHERE id = @id AND status = 'pending'
RETURNING *;

-- name: EndVerification :one
UPDATE verifications
SET status = @status, reason = @reason, updated_at = now()
WHERE id = @id AND status = 'pending'
RETURNING *;

-- name: CreateVerificationAttempt :exec
INSERT INTO verification_attempts (id, verification_id, channel, address, status, reason, sent_at, delivered_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8);

-- name: ListVerificationAttempts :many
SELECT * FROM verification_attempts
WHERE verification_id = ANY(@verification_ids::text[])
ORDER BY seq;

-- name: CountRecentSendsToRecipient :one
-- Messages actually sent to either address in the last hour, across every
-- verification in the project.
SELECT count(*)
FROM verification_attempts a
JOIN verifications v ON v.id = a.verification_id
WHERE v.project_id = @project_id AND v.mode = @mode
  AND a.status <> 'skipped'
  AND a.created_at > now() - interval '1 hour'
  AND ((a.address = 'phone' AND v.to_phone = sqlc.narg('phone')::text)
    OR (a.address = 'email' AND v.to_email = sqlc.narg('email')::text));
