-- +goose Up
-- What the people who run Twixt did to customers' projects from the admin
-- screens, and who did it. Written in the same transaction as the change,
-- and never updated.
CREATE TABLE operator_actions (
    id            text PRIMARY KEY,
    user_id       text NOT NULL REFERENCES users (id),
    project_id    text NOT NULL REFERENCES projects (id),
    action        text NOT NULL CHECK (action IN ('credit', 'suspend', 'resume', 'spend_limit')),
    -- The credit given or the limit set. Null for the others.
    amount_micros bigint CHECK (amount_micros >= 0),
    created_at    timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX operator_actions_project_idx ON operator_actions (project_id, created_at DESC);

-- +goose Down
DROP TABLE operator_actions;
