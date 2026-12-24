-- +goose Up
-- Live verification messages wait in verification_attempts until a worker
-- hands them to a provider, the same way live emails wait in emails: an
-- attempt is due while next_attempt_at is set.
--
-- No code is stored. A live code is derived from the verification's id and
-- a server secret, so the worker can compute it to send and the API can
-- compute it to check, and a copy of this database reveals no code.
ALTER TABLE verification_attempts
    ADD COLUMN provider_message_id text,
    ADD COLUMN send_attempts integer NOT NULL DEFAULT 0,
    ADD COLUMN next_attempt_at timestamptz,
    ADD COLUMN leased_until timestamptz,
    ADD CONSTRAINT verification_attempts_only_queued_are_due CHECK (next_attempt_at IS NULL OR status = 'queued');

CREATE INDEX verification_attempts_due_idx ON verification_attempts (next_attempt_at) WHERE next_attempt_at IS NOT NULL;

-- +goose Down
DROP INDEX verification_attempts_due_idx;
ALTER TABLE verification_attempts
    DROP CONSTRAINT verification_attempts_only_queued_are_due,
    DROP COLUMN leased_until, DROP COLUMN next_attempt_at, DROP COLUMN send_attempts, DROP COLUMN provider_message_id;
