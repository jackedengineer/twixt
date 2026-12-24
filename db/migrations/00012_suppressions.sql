-- +goose Up
-- Addresses a project must not email again: ones that hard-bounced, ones
-- whose owner complained, and ones the customer added by hand.
CREATE TABLE suppressions (
    id         text PRIMARY KEY,
    project_id text NOT NULL REFERENCES projects (id),
    mode       text NOT NULL CHECK (mode IN ('test', 'live')),
    address    text NOT NULL CHECK (address = lower(address)),
    reason     text NOT NULL CHECK (reason IN ('hard_bounce', 'complaint', 'manual')),
    -- The email whose bounce or complaint caused it, if one did.
    email_id   text REFERENCES emails (id),
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX suppressions_address_idx ON suppressions (project_id, mode, address);
CREATE INDEX suppressions_list_idx ON suppressions (project_id, mode, created_at DESC, id DESC);

-- A provider can report the same outcome twice. One event per outcome per
-- recipient keeps the timeline, and the webhooks, free of repeats.
CREATE UNIQUE INDEX email_events_outcome_idx ON email_events (email_id, type, recipient) WHERE recipient IS NOT NULL;

-- +goose Down
DROP INDEX email_events_outcome_idx;
DROP TABLE suppressions;
