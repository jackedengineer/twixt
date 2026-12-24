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
