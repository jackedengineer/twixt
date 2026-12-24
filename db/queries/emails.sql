-- name: CreateEmail :one
-- A due time is never later than the database's clock, which is the clock
-- the worker's claim compares it with. The API server's clock can run
-- ahead, and the email would then wait for a later pass for no reason.
INSERT INTO emails (
    id, project_id, mode, status, from_address, to_addresses, cc, bcc, reply_to,
    subject, html, text_body, headers, tags, metadata, cost_micros, next_attempt_at
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16,
    CASE WHEN sqlc.narg('next_attempt_at')::timestamptz IS NOT NULL THEN LEAST(sqlc.narg('next_attempt_at')::timestamptz, now()) END)
RETURNING *;

-- name: SetEmailStatus :one
UPDATE emails SET status = $2, updated_at = now() WHERE id = $1 RETURNING *;

-- name: GetEmail :one
SELECT * FROM emails WHERE id = $1 AND project_id = $2 AND mode = $3;

-- name: ListEmails :many
SELECT * FROM emails
WHERE project_id = @project_id AND mode = @mode
  AND (sqlc.narg('status')::text IS NULL OR status = sqlc.narg('status'))
  AND (sqlc.narg('after_created_at')::timestamptz IS NULL
       OR (created_at, id) < (sqlc.narg('after_created_at')::timestamptz, sqlc.narg('after_id')::text))
ORDER BY created_at DESC, id DESC
LIMIT @row_limit;

-- name: CreateEmailEvent :one
INSERT INTO email_events (id, email_id, type, recipient, detail) VALUES ($1, $2, $3, $4, $5)
RETURNING *;

-- name: ListEmailEvents :many
SELECT * FROM email_events WHERE email_id = ANY(@email_ids::text[]) ORDER BY seq;

-- name: LiveSpendToday :one
-- What the project has spent or is holding for live messages since
-- midnight India time. Failed emails and unsent verification messages cost
-- nothing.
SELECT (
    (SELECT coalesce(sum(e.cost_micros), 0) FROM emails e
     WHERE e.project_id = $1 AND e.mode = 'live' AND e.status <> 'failed'
       AND e.created_at >= date_trunc('day', now() AT TIME ZONE 'Asia/Kolkata') AT TIME ZONE 'Asia/Kolkata')
  + (SELECT coalesce(sum(a.cost_micros), 0) FROM verification_attempts a
     JOIN verifications v ON v.id = a.verification_id
     WHERE v.project_id = $1 AND v.mode = 'live'
       AND a.created_at >= date_trunc('day', now() AT TIME ZONE 'Asia/Kolkata') AT TIME ZONE 'Asia/Kolkata')
)::bigint;

-- name: ClaimDueEmails :many
-- Takes a batch of emails that are due and hides them from other workers.
UPDATE emails SET leased_until = now() + sqlc.arg('lease')::interval, send_attempts = send_attempts + 1
WHERE id IN (
    SELECT e.id FROM emails e
    WHERE e.next_attempt_at <= now() AND (e.leased_until IS NULL OR e.leased_until < now())
    ORDER BY e.next_attempt_at
    LIMIT sqlc.arg('batch')
    FOR UPDATE SKIP LOCKED
)
RETURNING *;

-- name: MarkEmailSent :one
UPDATE emails SET status = 'sent', provider_message_id = $2, next_attempt_at = NULL, leased_until = NULL, updated_at = now()
WHERE id = $1 AND status = 'queued'
RETURNING *;

-- name: MarkEmailFailed :one
UPDATE emails SET status = 'failed', next_attempt_at = NULL, leased_until = NULL, updated_at = now()
WHERE id = $1 AND status = 'queued'
RETURNING *;

-- name: RescheduleEmail :exec
UPDATE emails SET next_attempt_at = $2, leased_until = NULL WHERE id = $1 AND status = 'queued';

-- name: LockEmailForWorker :one
-- For the worker that records provider reports, which serves every tenant
-- and knows an email only by the id the provider echoes back.
SELECT * FROM emails WHERE id = $1 FOR UPDATE;

-- name: CreateEmailOutcomeEvent :one
-- Records what happened to one recipient. Returns no row when that outcome
-- is already recorded.
INSERT INTO email_events (id, email_id, type, recipient, detail) VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (email_id, type, recipient) WHERE recipient IS NOT NULL DO NOTHING
RETURNING *;
