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
-- check with the same remaining allowance. NO KEY: a row that refers to the
-- project holds a key-share lock on it, which FOR UPDATE would wait for, so
-- two requests that had each stored their message would wait on each other.
SELECT live_enabled_at, daily_spend_cap_micros, suspended_at, suspended_reason FROM projects WHERE id = $1 FOR NO KEY UPDATE;

-- name: LiveSpendToday :one
-- What the project has spent or is holding for live messages accepted since
-- midnight India time. Messages that were never sent cost nothing.
SELECT coalesce((
    SELECT spent_micros FROM live_spend_days
    WHERE project_id = $1 AND day = (now() AT TIME ZONE 'Asia/Kolkata')::date
), 0)::bigint;

-- name: AddLiveSpend :exec
-- Counts a live message accepted now towards today.
INSERT INTO live_spend_days (project_id, day, spent_micros)
VALUES (@project_id, (now() AT TIME ZONE 'Asia/Kolkata')::date, @amount_micros)
ON CONFLICT (project_id, day) DO UPDATE SET spent_micros = live_spend_days.spent_micros + EXCLUDED.spent_micros;

-- name: ReturnLiveSpend :exec
-- Takes a message that was never sent back off the day it was accepted on.
UPDATE live_spend_days SET spent_micros = greatest(spent_micros - @amount_micros, 0)
WHERE project_id = @project_id AND day = timezone('Asia/Kolkata', @accepted_at::timestamptz)::date;

-- name: GetProjectSending :one
SELECT live_enabled_at, daily_spend_cap_micros, suspended_at, suspended_reason FROM projects WHERE id = $1;

-- name: SuspendProject :execrows
-- Stops live sending. Work already queued is still sent: its cost was held
-- when it was accepted. A project already suspended keeps its first reason.
UPDATE projects SET suspended_at = now(), suspended_reason = @reason
WHERE id = @id AND suspended_at IS NULL;

-- name: ResumeProject :execrows
-- Switches live sending back on, and starts the project's record afresh.
UPDATE projects SET suspended_at = NULL, suspended_reason = NULL, live_enabled_at = now()
WHERE id = $1 AND suspended_at IS NOT NULL;

-- name: SetProjectSpendCap :execrows
UPDATE projects SET daily_spend_cap_micros = @cap_micros WHERE id = @id;

-- name: LockSignupCredits :exec
-- Makes sign-ups take turns at the remaining credits.
SELECT pg_advisory_xact_lock(hashtextextended('signup_credits', 0));

-- name: ClaimSignupCredit :one
-- Takes the next credit if fewer than @slots have been given. No row means
-- they are gone. Call LockSignupCredits first.
INSERT INTO signup_credits (slot, project_id, user_id, amount_micros)
SELECT count(*) + 1, @project_id::text, @user_id::text, @amount_micros::bigint FROM signup_credits
HAVING count(*) < @slots::bigint
RETURNING slot;

-- name: LiveSendingRecords :many
-- What each project that may send live has to show for its recent live
-- messages. Deliveries are counted from the later of @since and the moment
-- its live sending was last switched on; codes, which need time to be
-- used, between @codes_since and @codes_before.
--
-- This runs every half minute, so it must read the recent messages and no
-- others. Each date bound is stated twice: the plain one is what an index
-- on created_at can answer, and the one that depends on the project cannot
-- be. OFFSET 0 keeps the attempts a lookup per verification; without it
-- the planner reads every attempt ever made to join a week of them.
SELECT r.project_id,
       sum(r.sent)::bigint AS sent, sum(r.bounced)::bigint AS bounced, sum(r.complained)::bigint AS complained,
       sum(r.codes)::bigint AS codes, sum(r.codes_used)::bigint AS codes_used
FROM (
    SELECT v.project_id,
           count(*) FILTER (WHERE a.status IN ('sent', 'delivered', 'undelivered')) AS sent,
           count(*) FILTER (WHERE a.status = 'undelivered' AND a.reason = 'bounced') AS bounced,
           count(*) FILTER (WHERE a.reason = 'complained') AS complained,
           0::bigint AS codes, 0::bigint AS codes_used
    FROM verifications v
    JOIN projects p ON p.id = v.project_id
    CROSS JOIN LATERAL (
        SELECT a.status, a.reason FROM verification_attempts a
        WHERE a.verification_id = v.id AND a.channel = 'email'
        OFFSET 0) a
    WHERE v.mode = 'live' AND p.suspended_at IS NULL
      AND v.created_at >= @since::timestamptz
      AND v.created_at >= greatest(@since::timestamptz, p.live_enabled_at)
    GROUP BY v.project_id
  UNION ALL
    SELECT e.project_id,
           count(*) FILTER (WHERE e.status NOT IN ('queued', 'failed')),
           -- A temporary bounce is the receiving server's trouble, not the sender's.
           count(*) FILTER (WHERE EXISTS (
               SELECT 1 FROM email_events ev
               WHERE ev.email_id = e.id AND ev.type = 'email.bounced' AND ev.detail -> 'bounce' ->> 'type' = 'permanent')),
           count(*) FILTER (WHERE e.status = 'complained'),
           0, 0
    FROM emails e
    JOIN projects p ON p.id = e.project_id
    WHERE e.mode = 'live' AND p.suspended_at IS NULL
      AND e.created_at >= @since::timestamptz
      AND e.created_at >= greatest(@since::timestamptz, p.live_enabled_at)
    GROUP BY e.project_id
  UNION ALL
    SELECT v.project_id, 0, 0, 0,
           count(*), count(*) FILTER (WHERE v.status = 'verified')
    FROM verifications v
    JOIN projects p ON p.id = v.project_id
    WHERE v.mode = 'live' AND p.suspended_at IS NULL
      -- Sent to somebody: a blocked one never was.
      AND EXISTS (SELECT 1 FROM verification_attempts a
                  WHERE a.verification_id = v.id AND a.status IN ('sent', 'delivered', 'undelivered')
                  OFFSET 0)
      AND v.created_at >= @codes_since::timestamptz
      AND v.created_at >= greatest(@codes_since::timestamptz, p.live_enabled_at)
      AND v.created_at < @codes_before::timestamptz
    GROUP BY v.project_id
) r
GROUP BY r.project_id;
