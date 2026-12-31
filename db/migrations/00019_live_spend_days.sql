-- +goose Up
-- What each project has spent on live messages on each day, in Indian
-- time, kept as a running total. The daily limit is checked on every live
-- send, with the project locked, and adding up the day's messages each
-- time took longer with every message the project had ever sent.
--
-- billing.Hold adds to a day and billing.GiveBack takes away from it, in
-- the transaction that accepts or gives up the message.
CREATE TABLE live_spend_days (
    project_id   text NOT NULL REFERENCES projects (id),
    day          date NOT NULL,
    -- Micro-rupees spent or held for messages accepted on this day.
    spent_micros bigint NOT NULL CHECK (spent_micros >= 0),
    created_at   timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (project_id, day)
);

-- Today so far, counted the way the query this replaces counted it: failed
-- emails and unsent verification messages cost nothing.
INSERT INTO live_spend_days (project_id, day, spent_micros)
SELECT s.project_id, (now() AT TIME ZONE 'Asia/Kolkata')::date, sum(s.cost_micros)
FROM (
    SELECT e.project_id, e.cost_micros FROM emails e
    WHERE e.mode = 'live' AND e.status <> 'failed'
      AND e.created_at >= date_trunc('day', now() AT TIME ZONE 'Asia/Kolkata') AT TIME ZONE 'Asia/Kolkata'
    UNION ALL
    SELECT v.project_id, a.cost_micros FROM verification_attempts a
    JOIN verifications v ON v.id = a.verification_id
    WHERE v.mode = 'live'
      AND a.created_at >= date_trunc('day', now() AT TIME ZONE 'Asia/Kolkata') AT TIME ZONE 'Asia/Kolkata'
) s
GROUP BY s.project_id
HAVING sum(s.cost_micros) > 0;

-- +goose Down
DROP TABLE live_spend_days;
