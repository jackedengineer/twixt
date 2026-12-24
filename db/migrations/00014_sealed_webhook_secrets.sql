-- +goose Up
-- Signing secrets are now sealed by the application before they are stored
-- (AES-256-GCM, bound to the endpoint's id; see internal/sealed). The
-- column keeps its type: a sealed value is text beginning "enc:v1:". Rows
-- written earlier are sealed by the worker when it starts. This migration
-- only corrects the column's description, which said the value is readable.
COMMENT ON COLUMN webhook_endpoints.secret IS
    'Signing secret, sealed by the application with a key that is not in the database.';

-- +goose Down
COMMENT ON COLUMN webhook_endpoints.secret IS NULL;
