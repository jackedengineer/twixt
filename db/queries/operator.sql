-- These queries reach across projects. Only internal/operator may use them.

-- name: OperatorSummary :one
SELECT (SELECT count(*) FROM users)::bigint AS users,
       (SELECT count(*) FROM projects)::bigint AS projects,
       (SELECT count(*) FROM signup_credits)::bigint AS signup_credits_given;

-- name: OperatorListProjects :many
-- Newest first. @q matches part of a name or of an owner's address, or a
-- whole id; empty matches everything.
SELECT p.id, p.name, p.created_at, p.daily_spend_cap_micros, p.suspended_at, p.suspended_reason,
       (SELECT coalesce(array_agg(u.email ORDER BY u.email), '{}')::text[]
        FROM organization_members m JOIN users u ON u.id = m.user_id
        WHERE m.organization_id = p.organization_id) AS owners,
       coalesce((SELECT a.balance_micros FROM ledger_accounts a
                 WHERE a.project_id = p.id AND a.kind = 'wallet'), 0)::bigint AS available_micros
FROM projects p
WHERE (@q::text = '' OR p.id = @q::text OR position(lower(@q::text) IN lower(p.name)) > 0
       OR EXISTS (SELECT 1 FROM organization_members m JOIN users u ON u.id = m.user_id
                  WHERE m.organization_id = p.organization_id AND position(lower(@q::text) IN u.email) > 0))
  AND (sqlc.narg('after_created_at')::timestamptz IS NULL
       OR (p.created_at, p.id) < (sqlc.narg('after_created_at')::timestamptz, sqlc.narg('after_id')::text))
ORDER BY p.created_at DESC, p.id DESC
LIMIT @row_limit;

-- name: OperatorGetProject :one
SELECT p.id, p.name, p.created_at, p.daily_spend_cap_micros, p.suspended_at, p.suspended_reason,
       (SELECT coalesce(array_agg(u.email ORDER BY u.email), '{}')::text[]
        FROM organization_members m JOIN users u ON u.id = m.user_id
        WHERE m.organization_id = p.organization_id) AS owners,
       coalesce((SELECT a.balance_micros FROM ledger_accounts a
                 WHERE a.project_id = p.id AND a.kind = 'wallet'), 0)::bigint AS available_micros
FROM projects p WHERE p.id = $1;

-- name: OperatorProjectCursor :one
SELECT created_at FROM projects WHERE id = $1;

-- name: OperatorSendingCounts :many
-- Live messages of the given projects since @since: how many were sent,
-- bounced for good, and were marked as spam. OFFSET 0 keeps the attempts a
-- lookup per verification, as in LiveSendingRecords.
SELECT r.project_id, sum(r.sent)::bigint AS sent, sum(r.bounced)::bigint AS bounced, sum(r.complained)::bigint AS complained
FROM (
    SELECT v.project_id,
           count(*) FILTER (WHERE a.status IN ('sent', 'delivered', 'undelivered')) AS sent,
           count(*) FILTER (WHERE a.status = 'undelivered' AND a.reason = 'bounced') AS bounced,
           count(*) FILTER (WHERE a.reason = 'complained') AS complained
    FROM verifications v
    CROSS JOIN LATERAL (
        SELECT a.status, a.reason FROM verification_attempts a
        WHERE a.verification_id = v.id AND a.channel = 'email'
        OFFSET 0) a
    WHERE v.project_id = ANY(@project_ids::text[]) AND v.mode = 'live'
      AND v.created_at >= @since::timestamptz
    GROUP BY v.project_id
  UNION ALL
    SELECT e.project_id,
           count(*) FILTER (WHERE e.status NOT IN ('queued', 'failed')),
           count(*) FILTER (WHERE EXISTS (
               SELECT 1 FROM email_events ev
               WHERE ev.email_id = e.id AND ev.type = 'email.bounced' AND ev.detail -> 'bounce' ->> 'type' = 'permanent')),
           count(*) FILTER (WHERE e.status = 'complained')
    FROM emails e
    WHERE e.project_id = ANY(@project_ids::text[]) AND e.mode = 'live' AND e.created_at >= @since::timestamptz
    GROUP BY e.project_id
) r
GROUP BY r.project_id;

-- name: LockProject :one
-- Makes changes to one project take turns. No row means there is no such
-- project. NO KEY, as in LockProjectForSending.
SELECT id FROM projects WHERE id = $1 FOR NO KEY UPDATE;

-- name: RecordOperatorAction :exec
INSERT INTO operator_actions (id, user_id, project_id, action, amount_micros)
VALUES ($1, $2, $3, $4, $5);
