-- +goose Up
-- Live sending without a review. A project can send live from the moment
-- it exists, within a small daily limit, and is suspended, by a person or
-- by the checks in internal/guard, when its sending goes wrong.
ALTER TABLE projects
    ADD COLUMN suspended_at timestamptz,
    ADD COLUMN suspended_reason text
        CHECK (suspended_reason IN ('bounces', 'complaints', 'unused_codes', 'payment', 'manual')),
    ADD CONSTRAINT projects_suspension_has_reason CHECK ((suspended_at IS NULL) = (suspended_reason IS NULL));

-- Until now a project with no live_enabled_at had not been reviewed. Those
-- start on the new, smaller limit; reviewed projects keep theirs.
UPDATE projects SET daily_spend_cap_micros = 5000000, live_enabled_at = now() WHERE live_enabled_at IS NULL;

ALTER TABLE projects
    -- When live sending was last switched on. A project's record is judged
    -- from here, so one that is resumed starts again with a clean one. It
    -- stays nullable for now: the build before this one suspends a project
    -- by clearing it, and must keep working during a deploy or a rollback.
    ALTER COLUMN live_enabled_at SET DEFAULT now(),
    -- Micro-rupees. Five rupees a day until a person raises it.
    ALTER COLUMN daily_spend_cap_micros SET DEFAULT 5000000;

-- Credit given to the first accounts to sign up. The slot number is what
-- limits how many there can be: two sign-ups cannot both take the last.
CREATE TABLE signup_credits (
    slot          integer PRIMARY KEY CHECK (slot > 0),
    project_id    text NOT NULL UNIQUE REFERENCES projects (id),
    user_id       text NOT NULL UNIQUE REFERENCES users (id),
    amount_micros bigint NOT NULL CHECK (amount_micros > 0),
    created_at    timestamptz NOT NULL DEFAULT now()
);

-- A credit is money Twixt gives, kept apart from top_up, which is money a
-- customer paid and can be refunded.
ALTER TABLE ledger_transactions
    DROP CONSTRAINT ledger_transactions_kind_check,
    ADD CONSTRAINT ledger_transactions_kind_check
        CHECK (kind IN ('top_up', 'reserve', 'settle', 'release', 'refund', 'refund_reversal', 'credit'));

-- The sending checks read every project's recent live messages.
CREATE INDEX verifications_live_recent_idx ON verifications (created_at) WHERE mode = 'live';
CREATE INDEX emails_live_recent_idx ON emails (created_at) WHERE mode = 'live';

-- +goose Down
-- Fails, on purpose, if a credit has been recorded: the ledger is append-only.
DROP INDEX emails_live_recent_idx;
DROP INDEX verifications_live_recent_idx;
ALTER TABLE ledger_transactions
    DROP CONSTRAINT ledger_transactions_kind_check,
    ADD CONSTRAINT ledger_transactions_kind_check
        CHECK (kind IN ('top_up', 'reserve', 'settle', 'release', 'refund', 'refund_reversal'));
DROP TABLE signup_credits;
ALTER TABLE projects
    ALTER COLUMN daily_spend_cap_micros SET DEFAULT 500000000,
    ALTER COLUMN live_enabled_at DROP DEFAULT,
    DROP CONSTRAINT projects_suspension_has_reason,
    DROP COLUMN suspended_reason, DROP COLUMN suspended_at;
