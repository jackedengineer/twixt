-- name: CreateTopUp :one
INSERT INTO top_ups (id, project_id, created_by, amount_micros, provider_order_id, next_check_at)
VALUES (@id, @project_id, @created_by, @amount_micros, @provider_order_id, now() + @check_in::interval)
RETURNING *;

-- name: CountRecentUnpaidTopUps :one
SELECT count(*) FROM top_ups
WHERE project_id = $1 AND status <> 'paid' AND created_at > now() - interval '1 hour';

-- name: GetProjectTopUp :one
SELECT * FROM top_ups WHERE id = $1 AND project_id = $2;

-- name: GetTopUp :one
-- For the operator's command and the worker, which act for every project.
SELECT * FROM top_ups WHERE id = $1;

-- name: LockTopUp :one
SELECT * FROM top_ups WHERE id = $1 FOR UPDATE;

-- name: GetTopUpByPayment :one
SELECT * FROM top_ups WHERE provider_payment_id = $1;

-- name: MarkTopUpPaid :one
UPDATE top_ups SET status = 'paid', provider_payment_id = $2, paid_at = now(), next_check_at = NULL
WHERE id = $1
RETURNING *;

-- name: ClaimDueTopUps :many
-- Moving next_check_at forward hides the row from other workers. If this
-- worker dies, the row is due again when the lease lapses.
UPDATE top_ups SET next_check_at = now() + @lease::interval, checks = checks + 1
WHERE id IN (
    SELECT id FROM top_ups WHERE next_check_at <= now()
    ORDER BY next_check_at LIMIT @batch FOR UPDATE SKIP LOCKED
)
RETURNING *;

-- name: RescheduleTopUp :exec
-- Only if nothing brought the check forward since it was claimed: a webhook
-- that arrived meanwhile must not be forgotten.
UPDATE top_ups SET next_check_at = now() + @check_in::interval
WHERE id = @id AND next_check_at = @claimed;

-- name: ExpireTopUp :exec
UPDATE top_ups SET status = 'expired', next_check_at = NULL
WHERE id = @id AND status <> 'paid' AND next_check_at = @claimed;

-- name: CheckTopUpNow :exec
-- Orders of other applications on the same provider account match nothing.
UPDATE top_ups SET next_check_at = now() WHERE provider_order_id = $1 AND status <> 'paid';

-- name: CreateTopUpRefund :one
INSERT INTO top_up_refunds (id, top_up_id, project_id, amount_micros)
VALUES ($1, $2, $3, $4)
RETURNING *;

-- name: SumTopUpRefunds :one
SELECT COALESCE(SUM(amount_micros), 0)::bigint AS amount_micros
FROM top_up_refunds WHERE top_up_id = $1 AND status <> 'failed';

-- name: GetTopUpRefund :one
SELECT * FROM top_up_refunds WHERE id = $1;

-- name: LockTopUpRefund :one
SELECT * FROM top_up_refunds WHERE id = $1 FOR UPDATE;

-- name: ClaimDueTopUpRefunds :many
UPDATE top_up_refunds SET next_check_at = now() + @lease::interval, checks = checks + 1
WHERE id IN (
    SELECT id FROM top_up_refunds WHERE next_check_at <= now()
    ORDER BY next_check_at LIMIT @batch FOR UPDATE SKIP LOCKED
)
RETURNING *;

-- name: SetTopUpRefundProviderID :exec
UPDATE top_up_refunds SET provider_refund_id = $2 WHERE id = $1;

-- name: FinishTopUpRefund :exec
UPDATE top_up_refunds SET status = $2, next_check_at = NULL WHERE id = $1;

-- name: RescheduleTopUpRefund :exec
UPDATE top_up_refunds SET next_check_at = now() + @check_in::interval
WHERE id = @id AND status = 'pending' AND next_check_at = @claimed;

-- name: CheckTopUpRefundNow :execrows
-- The provider echoes our refund id, so this matches even when its webhook
-- arrives before we have stored the provider's id. It counts a finished
-- refund too: it is still one of ours.
UPDATE top_up_refunds SET next_check_at = CASE WHEN status = 'pending' THEN now() END
WHERE id = @id OR provider_refund_id = @provider_refund_id;
