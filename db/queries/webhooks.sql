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

-- name: ClaimDueWebhookDeliveries :many
-- Claims deliveries by pushing their next attempt into the future. If the
-- worker dies mid-request the lease lapses and the delivery is tried again:
-- at-least-once, never lost.
UPDATE webhook_deliveries d
SET attempts = d.attempts + 1, next_attempt_at = now() + @lease::interval
WHERE d.id IN (
    SELECT c.id FROM webhook_deliveries c
    WHERE c.status = 'pending' AND c.next_attempt_at <= now()
    ORDER BY c.next_attempt_at
    LIMIT @batch
    FOR UPDATE SKIP LOCKED
)
RETURNING d.*;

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
