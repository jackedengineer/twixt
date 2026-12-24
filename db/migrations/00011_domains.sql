-- +goose Up
-- Domains a project sends email from. A live domain is registered with the
-- mail provider, which checks the DNS records that prove control of it.
CREATE TABLE domains (
    id          text PRIMARY KEY,
    project_id  text NOT NULL REFERENCES projects (id),
    mode        text NOT NULL CHECK (mode IN ('test', 'live')),
    name        text NOT NULL CHECK (name = lower(name)),
    status      text NOT NULL CHECK (status IN ('pending', 'verified', 'failed')),
    -- What to publish, as [{"type", "name", "value"}].
    dns_records jsonb NOT NULL DEFAULT '[]',
    -- When the provider was last asked about it.
    checked_at  timestamptz NOT NULL DEFAULT now(),
    verified_at timestamptz,
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX domains_project_name_idx ON domains (project_id, mode, name);

-- The provider knows a domain by name alone, so two projects holding the
-- same live domain would share one registration: whoever published the
-- records would verify it for both. One live claim per name prevents that.
-- A failed claim gives the name up.
CREATE UNIQUE INDEX domains_live_claim_idx ON domains (name) WHERE mode = 'live' AND status IN ('pending', 'verified');

CREATE INDEX domains_check_idx ON domains (checked_at) WHERE mode = 'live' AND status IN ('pending', 'verified');

-- +goose Down
DROP TABLE domains;
