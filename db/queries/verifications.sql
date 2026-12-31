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
    channels, code_length, metadata, expires_at, ip_key
) VALUES (
    @id, @project_id, @mode, @status, @reason, @to_phone, @to_email, @recipient_key,
    @channels, @code_length, @metadata, now() + @expires_in::interval, @ip_key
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
-- As for emails, a due time is never later than the database's clock.
INSERT INTO verification_attempts (id, verification_id, channel, address, status, reason, sent_at, delivered_at, cost_micros, next_attempt_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9,
    CASE WHEN sqlc.narg('next_attempt_at')::timestamptz IS NOT NULL THEN LEAST(sqlc.narg('next_attempt_at')::timestamptz, now()) END);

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

-- name: LockVerificationIP :exec
-- Makes requests from one address take turns until the transaction ends,
-- so two at once cannot both pass a count that only one should.
SELECT pg_advisory_xact_lock(hashtextextended(encode(@ip_key::bytea, 'hex'), 0));

-- name: CountRecentVerificationsFromIP :one
-- Verifications one address started in the last hour, in this project and
-- mode.
SELECT count(*)
FROM verifications
WHERE project_id = @project_id AND mode = @mode AND ip_key = @ip_key::bytea
  AND created_at > now() - interval '1 hour';

-- name: ClaimDueVerificationAttempts :many
-- Takes a batch of attempts that are due and hides them from other workers.
UPDATE verification_attempts SET leased_until = now() + sqlc.arg('lease')::interval, send_attempts = send_attempts + 1
WHERE id IN (
    SELECT a.id FROM verification_attempts a
    WHERE a.next_attempt_at <= now() AND (a.leased_until IS NULL OR a.leased_until < now())
    ORDER BY a.next_attempt_at
    LIMIT sqlc.arg('batch')
    FOR UPDATE SKIP LOCKED
)
RETURNING *;

-- name: GetVerificationForWorker :one
-- For the delivery worker, which serves every tenant and reaches a
-- verification only through an attempt it has claimed.
SELECT * FROM verifications WHERE id = $1;

-- name: GetProjectNameForWorker :one
-- For the delivery worker: whose code this is, to say so in the email.
SELECT name FROM projects WHERE id = $1;

-- name: LockVerificationForWorker :one
SELECT * FROM verifications WHERE id = $1 FOR UPDATE;

-- name: MarkVerificationAttemptSent :execrows
UPDATE verification_attempts
SET status = 'sent', sent_at = now(), provider_message_id = $2, next_attempt_at = NULL, leased_until = NULL
WHERE id = $1 AND status = 'queued';

-- name: CloseVerificationAttempt :execrows
-- Ends a queued attempt that was never sent. It costs nothing.
UPDATE verification_attempts
SET status = $2, reason = $3, cost_micros = 0, next_attempt_at = NULL, leased_until = NULL
WHERE id = $1 AND status = 'queued';

-- name: RescheduleVerificationAttempt :exec
UPDATE verification_attempts SET next_attempt_at = $2, leased_until = NULL WHERE id = $1 AND status = 'queued';

-- name: ReleaseVerificationAttempt :exec
-- Puts back a claimed attempt that was not begun, as it was, for another
-- worker to take at once. A claim that has lapsed is no longer ours to give up.
UPDATE verification_attempts SET leased_until = NULL, send_attempts = send_attempts - 1
WHERE id = $1 AND status = 'queued' AND leased_until > now() AND send_attempts > 0;

-- name: LockVerificationOfAttempt :one
-- For the worker that records provider reports, which serves every tenant
-- and knows an attempt only by the id the provider echoes back.
SELECT v.* FROM verifications v
JOIN verification_attempts a ON a.verification_id = v.id
WHERE a.id = @attempt_id
FOR UPDATE OF v;

-- name: SetVerificationAttemptOutcome :exec
-- What became of a message after it was sent. The cost stands: it was sent.
UPDATE verification_attempts
SET status = @status, reason = @reason,
    delivered_at = CASE WHEN @status = 'delivered' THEN coalesce(delivered_at, now()) END
WHERE id = @id;
