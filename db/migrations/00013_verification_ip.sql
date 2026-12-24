-- +goose Up
-- Who asked for a verification, so one machine cannot request codes for
-- number after number. The end user's address is never stored: only a
-- SHA-256 of the project and the address (its /64 for IPv6), which is
-- enough to count by and useless for anything else. NULL when the
-- customer sent no address or one that identifies nobody.
ALTER TABLE verifications ADD COLUMN ip_key bytea;

CREATE INDEX verifications_ip_idx ON verifications (project_id, mode, ip_key, created_at)
    WHERE ip_key IS NOT NULL;

-- +goose Down
DROP INDEX verifications_ip_idx;
ALTER TABLE verifications DROP COLUMN ip_key;
