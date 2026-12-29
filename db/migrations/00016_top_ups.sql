-- +goose Up
-- Money a customer adds to the wallet through the payment provider.
--
-- A row is a request to pay, not a payment. The wallet is credited only
-- after the provider itself, asked directly, says the order was paid.
CREATE TABLE top_ups (
    id                  text PRIMARY KEY,
    project_id          text NOT NULL REFERENCES projects (id),
    created_by          text NOT NULL REFERENCES users (id),
    -- The provider counts in whole paise.
    amount_micros       bigint NOT NULL CHECK (amount_micros > 0 AND amount_micros % 10000 = 0),
    -- expired only means nobody is watching any more: a payment that turns
    -- up later is still credited.
    status              text NOT NULL DEFAULT 'created' CHECK (status IN ('created', 'paid', 'expired')),
    provider_order_id   text NOT NULL UNIQUE,
    provider_payment_id text UNIQUE,
    created_at          timestamptz NOT NULL DEFAULT now(),
    paid_at             timestamptz,
    checks              integer NOT NULL DEFAULT 0,
    -- When to ask the provider about this order. Set while there is
    -- anything left to learn; a webhook brings it forward.
    next_check_at       timestamptz,
    CONSTRAINT top_ups_paid_has_payment CHECK ((status = 'paid') = (provider_payment_id IS NOT NULL AND paid_at IS NOT NULL)),
    CONSTRAINT top_ups_paid_is_settled CHECK (status <> 'paid' OR next_check_at IS NULL)
);

CREATE INDEX top_ups_project_idx ON top_ups (project_id, created_at DESC);
CREATE INDEX top_ups_due_idx ON top_ups (next_check_at) WHERE next_check_at IS NOT NULL;

-- Money returned to the customer. It leaves the wallet in the transaction
-- that creates the row, so it cannot be spent while the refund is on its
-- way, and comes back if the provider refuses.
CREATE TABLE top_up_refunds (
    id                 text PRIMARY KEY,
    top_up_id          text NOT NULL REFERENCES top_ups (id),
    project_id         text NOT NULL REFERENCES projects (id),
    amount_micros      bigint NOT NULL CHECK (amount_micros > 0 AND amount_micros % 10000 = 0),
    status             text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'processed', 'failed')),
    provider_refund_id text UNIQUE,
    created_at         timestamptz NOT NULL DEFAULT now(),
    checks             integer NOT NULL DEFAULT 0,
    next_check_at      timestamptz DEFAULT now(),
    CONSTRAINT top_up_refunds_only_pending_are_due CHECK ((status = 'pending') = (next_check_at IS NOT NULL))
);

CREATE INDEX top_up_refunds_top_up_idx ON top_up_refunds (top_up_id);
CREATE INDEX top_up_refunds_due_idx ON top_up_refunds (next_check_at) WHERE next_check_at IS NOT NULL;

ALTER TABLE ledger_transactions
    DROP CONSTRAINT ledger_transactions_kind_check,
    ADD CONSTRAINT ledger_transactions_kind_check
        CHECK (kind IN ('top_up', 'reserve', 'settle', 'release', 'refund', 'refund_reversal'));

-- +goose Down
-- Fails, on purpose, if a refund has been recorded: the ledger is append-only.
ALTER TABLE ledger_transactions
    DROP CONSTRAINT ledger_transactions_kind_check,
    ADD CONSTRAINT ledger_transactions_kind_check CHECK (kind IN ('top_up', 'reserve', 'settle', 'release'));
DROP TABLE top_up_refunds;
DROP TABLE top_ups;
