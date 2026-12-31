-- name: CreateWebhookEndpoint :one
INSERT INTO webhook_endpoints (id, project_id, mode, url, events, description, secret)
VALUES ($1, $2, $3, $4, $5, $6, $7)
RETURNING *;

-- name: CountWebhookEndpoints :one
SELECT count(*) FROM webhook_endpoints
WHERE project_id = $1 AND mode = $2 AND deleted_at IS NULL;

-- name: GetWebhookEndpoint :one
SELECT * FROM webhook_endpoints
WHERE id = $1 AND project_id = $2 AND mode = $3 AND deleted_at IS NULL;

-- name: ListWebhookEndpoints :many
SELECT * FROM webhook_endpoints
WHERE project_id = $1 AND mode = $2 AND deleted_at IS NULL
ORDER BY created_at DESC, id DESC;

-- name: DeleteWebhookEndpoint :execrows
UPDATE webhook_endpoints SET deleted_at = now(), updated_at = now()
WHERE id = $1 AND project_id = $2 AND mode = $3 AND deleted_at IS NULL;

-- name: DisableWebhookEndpoint :exec
UPDATE webhook_endpoints SET status = 'disabled', disabled_reason = $2, updated_at = now()
WHERE id = $1 AND status = 'enabled';

-- name: ListEndpointsForEvent :many
-- Endpoints that should receive an event of this type.
SELECT * FROM webhook_endpoints
WHERE project_id = @project_id AND mode = @mode
  AND deleted_at IS NULL AND status = 'enabled'
  AND (events @> ARRAY['*'] OR events @> ARRAY[@type::text]);

-- name: CreateWebhookDelivery :exec
INSERT INTO webhook_deliveries (id, event_id, endpoint_id)
VALUES ($1, $2, $3)
ON CONFLICT (event_id, endpoint_id) DO NOTHING;

-- name: ClaimDueWebhookDelivery :one
-- Claims the delivery that has waited longest by pushing its next attempt
-- into the future. If the worker dies mid-request the lease lapses and the
-- delivery is tried again: at-least-once, never lost. Deliveries to the
-- endpoints in @skip are left where they are. No row means nothing is due.
UPDATE webhook_deliveries d
SET attempts = d.attempts + 1, next_attempt_at = now() + @lease::interval
WHERE d.id = (
    SELECT c.id FROM webhook_deliveries c
    WHERE c.status = 'pending' AND c.next_attempt_at <= now()
      AND NOT (c.endpoint_id = ANY(@skip::text[]))
    ORDER BY c.next_attempt_at
    LIMIT 1
    FOR UPDATE SKIP LOCKED
)
RETURNING d.*;

-- name: ReleaseWebhookDelivery :exec
-- Puts back a claimed delivery that was not attempted, as it was.
UPDATE webhook_deliveries
SET attempts = attempts - 1, next_attempt_at = now()
WHERE id = $1 AND status = 'pending' AND attempts > 0;

-- name: GetWebhookDeliveryTarget :one
SELECT sqlc.embed(e), sqlc.embed(w)
FROM webhook_deliveries d
JOIN events e ON e.id = d.event_id
JOIN webhook_endpoints w ON w.id = d.endpoint_id
WHERE d.id = $1;

-- name: CompleteWebhookDelivery :exec
UPDATE webhook_deliveries
SET status = @status, last_response_status = @last_response_status, last_error = @last_error, completed_at = now()
WHERE id = @id AND status = 'pending';

-- name: RescheduleWebhookDelivery :exec
UPDATE webhook_deliveries
SET next_attempt_at = now() + @retry_in::interval,
    last_response_status = @last_response_status, last_error = @last_error
WHERE id = @id AND status = 'pending';

-- name: ListWebhookDeliveriesForEvents :many
SELECT * FROM webhook_deliveries WHERE event_id = ANY(@event_ids::text[]) ORDER BY created_at, id;

-- name: ListWebhookSecretsToSeal :many
-- Secrets not sealed with the current key: plain text from before sealing
-- existed, or sealed with a key that is being rotated out. Every tenant's,
-- because this is maintenance by the worker, not a customer's request.
SELECT id, secret FROM webhook_endpoints
WHERE secret NOT LIKE @current_prefix::text || '%'
ORDER BY id
LIMIT 500;

-- name: SetWebhookSecret :exec
-- Replaces a stored secret only if it is still the one that was read.
UPDATE webhook_endpoints SET secret = @secret WHERE id = @id AND secret = @was;
