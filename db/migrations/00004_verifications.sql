-- +goose Up
-- Countries a project may send verification messages to, as ISO 3166-1
-- alpha-2 codes. Narrow by default: an attacker pumping messages to
-- expensive destinations is the commonest way a wallet is drained.
ALTER TABLE projects ADD COLUMN allowed_countries text[] NOT NULL DEFAULT '{IN}';

-- A verification proves that a person controls a phone number or an email
-- address. It is never deleted and a final status never changes, so a
-- caller can always find out what happened.
CREATE TABLE verifications (
    id               text PRIMARY KEY,
    project_id       text NOT NULL REFERENCES projects (id),
    mode             text NOT NULL CHECK (mode IN ('test', 'live')),
    status           text NOT NULL CHECK (status IN ('pending', 'verified', 'failed', 'expired', 'canceled', 'blocked')),
    reason           text,
    to_phone         text,
    to_email         text,
    -- SHA-256 of the primary address (the phone number when there is one).
    -- At most one pending verification exists per recipient, so asking
    -- again cannot be used to obtain a fresh set of guesses.
    recipient_key    bytea NOT NULL CHECK (octet_length(recipient_key) = 32),
    channels         text[] NOT NULL CHECK (cardinality(channels) BETWEEN 1 AND 3),
    code_length      integer NOT NULL CHECK (code_length BETWEEN 4 AND 8),
    failed_checks    integer NOT NULL DEFAULT 0 CHECK (failed_checks >= 0),
    send_count       integer NOT NULL DEFAULT 0 CHECK (send_count >= 0),
    last_sent_at     timestamptz,
    -- Which address the entered code was sent to. Only that address is
    -- proven; the other one, if any, is not.
    verified_address text CHECK (verified_address IN ('phone', 'email')),
    verified_channel text,
    verified_at      timestamptz,
    metadata         jsonb NOT NULL DEFAULT '{}',
    expires_at       timestamptz NOT NULL,
    created_at       timestamptz NOT NULL DEFAULT now(),
    updated_at       timestamptz NOT NULL DEFAULT now(),
    CHECK (to_phone IS NOT NULL OR to_email IS NOT NULL),
    -- Every ending other than success says why.
    CHECK (status <> 'pending' OR reason IS NULL),
    CHECK (status IN ('pending', 'verified') OR reason IS NOT NULL),
    CHECK ((status = 'verified') = (verified_at IS NOT NULL AND verified_address IS NOT NULL))
);

CREATE UNIQUE INDEX verifications_one_pending_per_recipient_idx
    ON verifications (project_id, mode, recipient_key) WHERE status = 'pending';
CREATE INDEX verifications_list_idx ON verifications (project_id, mode, created_at DESC, id DESC);
CREATE INDEX verifications_phone_idx ON verifications (project_id, mode, to_phone) WHERE to_phone IS NOT NULL;
CREATE INDEX verifications_email_idx ON verifications (project_id, mode, to_email) WHERE to_email IS NOT NULL;

-- One row per message Twixt tried to send, including channels it skipped,
-- so the timeline explains itself.
CREATE TABLE verification_attempts (
    id              text PRIMARY KEY,
    -- Orders attempts made within one transaction, where timestamps tie.
    seq             bigint GENERATED ALWAYS AS IDENTITY,
    verification_id text NOT NULL REFERENCES verifications (id),
    channel         text NOT NULL CHECK (channel IN ('sms', 'whatsapp', 'email')),
    address         text NOT NULL CHECK (address IN ('phone', 'email')),
    status          text NOT NULL CHECK (status IN ('queued', 'sent', 'delivered', 'undelivered', 'skipped')),
    reason          text,
    cost_micros     bigint NOT NULL DEFAULT 0 CHECK (cost_micros >= 0),
    sent_at         timestamptz,
    delivered_at    timestamptz,
    created_at      timestamptz NOT NULL DEFAULT clock_timestamp()
);

CREATE INDEX verification_attempts_verification_idx ON verification_attempts (verification_id, seq);

-- +goose Down
DROP TABLE verification_attempts;
DROP TABLE verifications;
ALTER TABLE projects DROP COLUMN allowed_countries;
