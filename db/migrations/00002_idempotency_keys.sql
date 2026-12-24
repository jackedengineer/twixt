-- +goose Up
-- One row per (project, mode, client-chosen key). The primary key is the
-- mechanism: two concurrent requests with the same key race on this insert
-- and the database picks exactly one winner.
CREATE TABLE idempotency_keys (
    project_id      text NOT NULL REFERENCES projects (id),
    mode            text NOT NULL CHECK (mode IN ('test', 'live')),
    key             text NOT NULL CHECK (char_length(key) BETWEEN 1 AND 255),
    -- SHA-256 over method, path and body, so a key reused for a different
    -- request is detected instead of answered with the wrong response.
    request_hash    bytea NOT NULL CHECK (octet_length(request_hash) = 32),
    state           text NOT NULL CHECK (state IN ('in_progress', 'completed')),
    locked_at       timestamptz NOT NULL DEFAULT now(),
    response_status integer,
    response_body   bytea,
    created_at      timestamptz NOT NULL DEFAULT now(),
    expires_at      timestamptz NOT NULL,
    PRIMARY KEY (project_id, mode, key),
    CHECK (state = 'in_progress' OR (response_status IS NOT NULL AND response_body IS NOT NULL))
);

CREATE INDEX idempotency_keys_expires_at_idx ON idempotency_keys (expires_at);

-- +goose Down
DROP TABLE idempotency_keys;
