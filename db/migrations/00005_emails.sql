-- +goose Up
-- A transactional email. `status` is a summary for filtering; the rows in
-- email_events are the record of what actually happened, per recipient.
CREATE TABLE emails (
    id           text PRIMARY KEY,
    project_id   text NOT NULL REFERENCES projects (id),
    mode         text NOT NULL CHECK (mode IN ('test', 'live')),
    status       text NOT NULL CHECK (status IN ('queued', 'sent', 'delivered', 'bounced', 'complained', 'failed')),
    from_address text NOT NULL,
    to_addresses text[] NOT NULL CHECK (cardinality(to_addresses) >= 1),
    cc           text[] NOT NULL DEFAULT '{}',
    bcc          text[] NOT NULL DEFAULT '{}',
    reply_to     text[] NOT NULL DEFAULT '{}',
    subject      text NOT NULL,
    html         text,
    text_body    text,
    headers      jsonb NOT NULL DEFAULT '{}',
    tags         text[] NOT NULL DEFAULT '{}',
    metadata     jsonb NOT NULL DEFAULT '{}',
    created_at   timestamptz NOT NULL DEFAULT now(),
    updated_at   timestamptz NOT NULL DEFAULT now(),
    CHECK (html IS NOT NULL OR text_body IS NOT NULL),
    CHECK (cardinality(to_addresses) + cardinality(cc) + cardinality(bcc) <= 50)
);

CREATE INDEX emails_list_idx ON emails (project_id, mode, created_at DESC, id DESC);

-- Append-only timeline. Events about one recipient name it; events about
-- the whole message (queued, sent) do not.
CREATE TABLE email_events (
    id          text PRIMARY KEY,
    -- Orders events written in one transaction, where timestamps tie.
    seq         bigint GENERATED ALWAYS AS IDENTITY,
    email_id    text NOT NULL REFERENCES emails (id),
    type        text NOT NULL,
    recipient   text,
    -- Structured explanation for bounces and complaints.
    detail      jsonb,
    occurred_at timestamptz NOT NULL DEFAULT clock_timestamp()
);

CREATE INDEX email_events_email_idx ON email_events (email_id, seq);

-- +goose Down
DROP TABLE email_events;
DROP TABLE emails;
