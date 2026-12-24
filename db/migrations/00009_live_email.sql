-- +goose Up
-- Live sending. A project sends real messages only once it has been
-- approved, and never spends more in a day than its limit, so one abused
-- form cannot drain a wallet.
ALTER TABLE projects
    ADD COLUMN live_enabled_at timestamptz,
    -- Micro-rupees. The default is 500 rupees a day.
    ADD COLUMN daily_spend_cap_micros bigint NOT NULL DEFAULT 500000000
        CHECK (daily_spend_cap_micros >= 0);

-- The emails table is also the queue of live emails waiting to be handed
-- to the mail provider: an email is due while next_attempt_at is set. One
-- table means an email and its place in the queue can never disagree.
ALTER TABLE emails
    -- What the email costs, in micro-rupees. Held from the wallet when the
    -- email is queued, with the email's id as the ledger reference.
    ADD COLUMN cost_micros bigint NOT NULL DEFAULT 0 CHECK (cost_micros >= 0),
    ADD COLUMN provider_message_id text,
    ADD COLUMN send_attempts integer NOT NULL DEFAULT 0,
    ADD COLUMN next_attempt_at timestamptz,
    -- Hides a claimed email from other workers. If a worker dies, the
    -- email reappears when the lease lapses.
    ADD COLUMN leased_until timestamptz,
    ADD CONSTRAINT emails_only_queued_are_due CHECK (next_attempt_at IS NULL OR status = 'queued');

CREATE INDEX emails_due_idx ON emails (next_attempt_at) WHERE next_attempt_at IS NOT NULL;

-- +goose Down
DROP INDEX emails_due_idx;
ALTER TABLE emails
    DROP CONSTRAINT emails_only_queued_are_due,
    DROP COLUMN leased_until, DROP COLUMN next_attempt_at, DROP COLUMN send_attempts,
    DROP COLUMN provider_message_id, DROP COLUMN cost_micros;
ALTER TABLE projects DROP COLUMN daily_spend_cap_micros, DROP COLUMN live_enabled_at;
