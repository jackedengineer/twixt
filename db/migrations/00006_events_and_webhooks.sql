-- +goose Up
-- An event records that something happened to an object, with a snapshot of
-- the object as the API returned it at that moment. It is written in the
-- same transaction as the change, so an event exists if and only if the
-- change was committed. Webhook deliveries are made from these rows.
CREATE TABLE events (
    id            text PRIMARY KEY,
    -- Global order of creation; the worker dispatches in this order.
    seq           bigint GENERATED ALWAYS AS IDENTITY,
    project_id    text NOT NULL REFERENCES projects (id),
    mode          text NOT NULL CHECK (mode IN ('test', 'live')),
    type          text NOT NULL,
    object_type   text NOT NULL,
    object_id     text NOT NULL,
    -- Position among this object's events. Deliveries can arrive out of
    -- order; a receiver uses this to ignore a stale one.
    sequence      integer NOT NULL CHECK (sequence >= 1),
    -- json, not jsonb: the snapshot keeps the API's field order.
    data          json NOT NULL,
    created_at    timestamptz NOT NULL DEFAULT clock_timestamp(),
    -- Set once deliveries have been created for every matching endpoint.
    dispatched_at timestamptz,
    UNIQUE (object_id, sequence)
);

CREATE INDEX events_list_idx ON events (project_id, mode, created_at DESC, id DESC);
CREATE INDEX events_undispatched_idx ON events (seq) WHERE dispatched_at IS NULL;

CREATE TABLE webhook_endpoints (
    id              text PRIMARY KEY,
    project_id      text NOT NULL REFERENCES projects (id),
    mode            text NOT NULL CHECK (mode IN ('test', 'live')),
    url             text NOT NULL CHECK (char_length(url) BETWEEN 1 AND 2048),
    -- Event types to deliver; '*' means all.
    events          text[] NOT NULL CHECK (cardinality(events) >= 1),
    description     text NOT NULL DEFAULT '',
    -- The signing secret. It must be readable to sign each delivery, so
    -- unlike an API key it cannot be stored as a hash.
    secret          text NOT NULL,
    status          text NOT NULL DEFAULT 'enabled' CHECK (status IN ('enabled', 'disabled')),
    disabled_reason text,
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now(),
    -- Soft delete: past deliveries keep pointing at their endpoint.
    deleted_at      timestamptz,
    CHECK ((status = 'disabled') = (disabled_reason IS NOT NULL))
);

CREATE INDEX webhook_endpoints_project_idx ON webhook_endpoints (project_id, mode) WHERE deleted_at IS NULL;

-- One row per (event, endpoint): the attempt history collapses into its
-- latest outcome and the time of the next try.
CREATE TABLE webhook_deliveries (
    id                   text PRIMARY KEY,
    event_id             text NOT NULL REFERENCES events (id),
    endpoint_id          text NOT NULL REFERENCES webhook_endpoints (id),
    status               text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'succeeded', 'failed')),
    attempts             integer NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    next_attempt_at      timestamptz NOT NULL DEFAULT now(),
    last_response_status integer,
    last_error           text,
    created_at           timestamptz NOT NULL DEFAULT now(),
    completed_at         timestamptz,
    UNIQUE (event_id, endpoint_id),
    CHECK ((status = 'pending') = (completed_at IS NULL))
);

CREATE INDEX webhook_deliveries_due_idx ON webhook_deliveries (next_attempt_at) WHERE status = 'pending';

-- +goose Down
DROP TABLE webhook_deliveries;
DROP TABLE webhook_endpoints;
DROP TABLE events;
