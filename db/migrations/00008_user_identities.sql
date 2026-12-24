-- +goose Up
-- Which provider accounts a user has signed in with. The provider's own id
-- for the account (subject) is stable even if the person changes their
-- email there.
CREATE TABLE user_identities (
    provider   text NOT NULL CHECK (provider IN ('google', 'github')),
    subject    text NOT NULL CHECK (char_length(subject) BETWEEN 1 AND 255),
    user_id    text NOT NULL REFERENCES users (id),
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (provider, subject)
);

CREATE INDEX user_identities_user_idx ON user_identities (user_id);

-- +goose Down
DROP TABLE user_identities;
