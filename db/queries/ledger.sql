-- name: EnsureProjectLedgerAccounts :exec
INSERT INTO ledger_accounts (id, project_id, kind)
VALUES (@wallet_id, @project_id, 'wallet'),
       (@reserved_id, @project_id, 'reserved')
ON CONFLICT DO NOTHING;

-- name: GetProjectLedgerAccounts :many
SELECT id, kind, balance_micros
FROM ledger_accounts
WHERE project_id = $1;

-- name: CreateLedgerTransaction :one
-- Returns no row when the project has already recorded this (kind, reference).
INSERT INTO ledger_transactions (id, project_id, kind, reference)
VALUES ($1, $2, $3, $4)
ON CONFLICT (project_id, kind, reference) DO NOTHING
RETURNING id;

-- name: CreateLedgerEntry :exec
INSERT INTO ledger_entries (transaction_id, account_id, amount_micros)
VALUES ($1, $2, $3);

-- name: GetLedgerTransactionAmount :one
-- The amount a transaction moved into the given account.
SELECT COALESCE(SUM(e.amount_micros), 0)::bigint AS amount_micros
FROM ledger_transactions t
JOIN ledger_entries e ON e.transaction_id = t.id
WHERE t.kind = $1 AND t.reference = $2 AND t.project_id = $3 AND e.account_id = $4;

-- name: SumLedgerEntries :one
SELECT COALESCE(SUM(amount_micros), 0)::bigint AS total FROM ledger_entries;

-- name: ListWalletActivity :many
-- Money in (top-ups, credits) and money out (settled charges, refunds), newest first. Holds
-- and their release are not activity: nothing has left the wallet for good.
SELECT t.id, t.kind, t.reference, t.created_at,
       (SELECT max(e.amount_micros) FROM ledger_entries e WHERE e.transaction_id = t.id)::bigint AS amount_micros
FROM ledger_transactions t
WHERE t.project_id = @project_id AND t.kind IN ('top_up', 'credit', 'settle', 'refund', 'refund_reversal')
  AND (sqlc.narg('after_created_at')::timestamptz IS NULL
       OR (t.created_at, t.id) < (sqlc.narg('after_created_at')::timestamptz, sqlc.narg('after_id')::text))
ORDER BY t.created_at DESC, t.id DESC
LIMIT @row_limit;

-- name: GetWalletActivityCursor :one
SELECT created_at FROM ledger_transactions
WHERE id = $1 AND project_id = $2 AND kind IN ('top_up', 'credit', 'settle', 'refund', 'refund_reversal');

-- name: GetWalletTransaction :one
SELECT t.id, t.kind, t.reference, t.created_at,
       (SELECT max(e.amount_micros) FROM ledger_entries e WHERE e.transaction_id = t.id)::bigint AS amount_micros
FROM ledger_transactions t
WHERE t.project_id = $1 AND t.kind = $2 AND t.reference = $3;
