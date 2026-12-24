-- +goose Up
-- People who sign in to the dashboard. API keys identify programs; users
-- identify people. A user reaches a project through membership of the
-- organization that owns it.
CREATE TABLE users (
    id         text PRIMARY KEY,
    -- Stored lower-cased, so uniqueness does not depend on how it was typed.
    email      text NOT NULL UNIQUE CHECK (email = lower(email) AND char_length(email) BETWEEN 3 AND 254),
    name       text NOT NULL DEFAULT '' CHECK (char_length(name) <= 120),
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE organization_members (
    organization_id text NOT NULL REFERENCES organizations (id),
    user_id         text NOT NULL REFERENCES users (id),
    role            text NOT NULL DEFAULT 'owner' CHECK (role IN ('owner')),
    created_at      timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (organization_id, user_id)
);

CREATE INDEX organization_members_user_idx ON organization_members (user_id);

-- A browser session. The cookie holds a random token; only its SHA-256 is
-- stored, so reading this table does not let anyone sign in.
CREATE TABLE sessions (
    id         text PRIMARY KEY,
    token_hash bytea NOT NULL UNIQUE CHECK (octet_length(token_hash) = 32),
    user_id    text NOT NULL REFERENCES users (id),
    created_at timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL
);

CREATE INDEX sessions_user_idx ON sessions (user_id);
CREATE INDEX sessions_expires_idx ON sessions (expires_at);

-- +goose Down
DROP TABLE sessions;
DROP TABLE organization_members;
DROP TABLE users;
