-- +goose Up
-- Double-entry ledger for prepaid wallets.
--
-- Money never lives in a mutable balance that code adds to or subtracts
-- from. Every movement is a transaction made of entries that sum to zero,
-- and entries are never changed or deleted. The rules that matter are
-- enforced here, in the database, so no code path can break them:
--
--   * entries of a transaction sum to zero       (deferred constraint trigger)
--   * entries are append-only                    (trigger)
--   * a project account can never go negative    (check constraint)
--
-- Amounts are integers in micro-rupees (1 INR = 1,000,000), because a single
-- email costs a fraction of a paisa.

CREATE TABLE ledger_accounts (
    id            text PRIMARY KEY,
    -- NULL for platform accounts, which are the other side of every
    -- movement in or out of a customer's wallet.
    project_id    text REFERENCES projects (id),
    kind          text NOT NULL CHECK (kind IN ('wallet', 'reserved', 'funding', 'revenue')),
    currency      text NOT NULL DEFAULT 'INR' CHECK (currency = 'INR'),
    -- Maintained by trigger for project accounts only. Platform accounts
    -- are not cached, so they never become a row every request contends on.
    balance_micros bigint NOT NULL DEFAULT 0,
    created_at    timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ledger_accounts_kind_matches_owner CHECK (
        (project_id IS NOT NULL AND kind IN ('wallet', 'reserved'))
        OR (project_id IS NULL AND kind IN ('funding', 'revenue'))
    ),
    CONSTRAINT ledger_accounts_no_overdraft CHECK (balance_micros >= 0)
);

CREATE UNIQUE INDEX ledger_accounts_project_kind_idx ON ledger_accounts (project_id, kind) WHERE project_id IS NOT NULL;
CREATE UNIQUE INDEX ledger_accounts_platform_kind_idx ON ledger_accounts (kind) WHERE project_id IS NULL;

INSERT INTO ledger_accounts (id, kind) VALUES
    ('acct_platform_funding', 'funding'),
    ('acct_platform_revenue', 'revenue');

CREATE TABLE ledger_transactions (
    id         text PRIMARY KEY,
    project_id text NOT NULL REFERENCES projects (id),
    kind       text NOT NULL CHECK (kind IN ('top_up', 'reserve', 'settle', 'release')),
    -- What caused this movement, e.g. a payment ID or a message ID. Unique
    -- per project and kind, so replaying the same cause can never move money
    -- twice, and one project's references can never collide with another's.
    reference  text NOT NULL CHECK (char_length(reference) BETWEEN 1 AND 255),
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (project_id, kind, reference)
);

CREATE INDEX ledger_transactions_project_idx ON ledger_transactions (project_id, created_at DESC);

-- A reservation is resolved exactly once: settled or released, never both.
CREATE UNIQUE INDEX ledger_transactions_resolution_idx ON ledger_transactions (project_id, reference)
    WHERE kind IN ('settle', 'release');

CREATE TABLE ledger_entries (
    id             bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    transaction_id text NOT NULL REFERENCES ledger_transactions (id),
    account_id     text NOT NULL REFERENCES ledger_accounts (id),
    -- Positive increases the account's balance, negative decreases it.
    amount_micros  bigint NOT NULL CHECK (amount_micros <> 0),
    created_at     timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX ledger_entries_transaction_idx ON ledger_entries (transaction_id);
CREATE INDEX ledger_entries_account_idx ON ledger_entries (account_id, id);

-- +goose StatementBegin
CREATE FUNCTION ledger_apply_entry() RETURNS trigger AS $$
BEGIN
    UPDATE ledger_accounts
    SET balance_micros = balance_micros + NEW.amount_micros
    WHERE id = NEW.account_id AND project_id IS NOT NULL;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd

CREATE TRIGGER ledger_entries_apply
    AFTER INSERT ON ledger_entries
    FOR EACH ROW EXECUTE FUNCTION ledger_apply_entry();

-- +goose StatementBegin
CREATE FUNCTION ledger_check_balanced() RETURNS trigger AS $$
DECLARE
    total bigint;
BEGIN
    SELECT COALESCE(SUM(amount_micros), 0) INTO total
    FROM ledger_entries WHERE transaction_id = NEW.transaction_id;
    IF total <> 0 THEN
        RAISE EXCEPTION 'ledger transaction % is unbalanced by % micros', NEW.transaction_id, total
            USING ERRCODE = 'check_violation', CONSTRAINT = 'ledger_entries_balanced';
    END IF;
    RETURN NULL;
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd

-- Deferred to commit, so a transaction's entries can be inserted one by one.
CREATE CONSTRAINT TRIGGER ledger_entries_balanced
    AFTER INSERT ON ledger_entries
    DEFERRABLE INITIALLY DEFERRED
    FOR EACH ROW EXECUTE FUNCTION ledger_check_balanced();

-- +goose StatementBegin
CREATE FUNCTION ledger_forbid_change() RETURNS trigger AS $$
BEGIN
    RAISE EXCEPTION '% is append-only', TG_TABLE_NAME USING ERRCODE = 'restrict_violation';
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd

CREATE TRIGGER ledger_entries_append_only
    BEFORE UPDATE OR DELETE ON ledger_entries
    FOR EACH ROW EXECUTE FUNCTION ledger_forbid_change();

CREATE TRIGGER ledger_transactions_append_only
    BEFORE UPDATE OR DELETE ON ledger_transactions
    FOR EACH ROW EXECUTE FUNCTION ledger_forbid_change();

-- +goose Down
DROP TABLE ledger_entries;
DROP TABLE ledger_transactions;
DROP TABLE ledger_accounts;
DROP FUNCTION ledger_forbid_change();
DROP FUNCTION ledger_check_balanced();
DROP FUNCTION ledger_apply_entry();
