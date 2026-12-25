-- +goose Up
-- A verification code can bounce or draw a complaint as any email can. The
-- suppression then points at the verification that caused it.
ALTER TABLE suppressions
    ADD COLUMN verification_id text REFERENCES verifications (id),
    ADD CONSTRAINT suppressions_one_cause CHECK (email_id IS NULL OR verification_id IS NULL);

-- +goose Down
ALTER TABLE suppressions DROP CONSTRAINT suppressions_one_cause, DROP COLUMN verification_id;
