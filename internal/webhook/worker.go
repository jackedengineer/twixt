package webhook

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jackedengineer/twixt/internal/id"
	"github.com/jackedengineer/twixt/internal/sealed"
	"github.com/jackedengineer/twixt/internal/store"
)

// retryDelays is how long to wait after each failed attempt: about three
// days in all, so an endpoint that is down over a weekend misses nothing.
var retryDelays = []time.Duration{
	5 * time.Second, 5 * time.Minute, 30 * time.Minute, 2 * time.Hour,
	5 * time.Hour, 10 * time.Hour, 14 * time.Hour, 20 * time.Hour, 24 * time.Hour,
}

// MaxAttempts is how many times one delivery is tried before it fails.
var MaxAttempts = len(retryDelays) + 1

const (
	// lease is how long a claimed delivery is hidden from other workers.
	// It must exceed the request timeout; if the worker dies, the delivery
	// reappears when the lease lapses.
	lease = 2 * time.Minute
	// deliveryTimeout is how long one claimed delivery may take, from
	// reading where it goes to recording how it went. The request itself
	// is cut off sooner, by the client.
	deliveryTimeout = 30 * time.Second
	// dispatchBatch is how many events one round turns into deliveries.
	dispatchBatch = 50
	// Senders is how many deliveries a worker makes at once.
	Senders = 8
	// perEndpoint is how many of them may be to the same endpoint, so one
	// that answers slowly leaves the rest free for everybody else's.
	perEndpoint = 2
	// rest is how long an endpoint that did not answer at all is left
	// alone. Without it a backlog for a dead endpoint would be tried one
	// timeout after another.
	rest = 30 * time.Second
)

// Payload is the body of a webhook delivery, and the event object the API
// returns. Data is the object as the API returned it when the event
// occurred.
type Payload struct {
	ID        string          `json:"id"`
	Object    string          `json:"object"`
	Type      string          `json:"type"`
	Mode      string          `json:"mode"`
	Sequence  int32           `json:"sequence"`
	CreatedAt time.Time       `json:"created_at"`
	Data      json.RawMessage `json:"data"`
}

// PayloadOf builds the payload for an event.
func PayloadOf(e store.Event) Payload {
	return Payload{ID: e.ID, Object: "event", Type: e.Type, Mode: e.Mode, Sequence: e.Sequence, CreatedAt: e.CreatedAt, Data: json.RawMessage(e.Data)}
}

// Worker turns events into deliveries and makes them.
type Worker struct {
	pool   *pgxpool.Pool
	client *http.Client
	log    *slog.Logger
	// secrets opens the signing secrets, which are stored sealed.
	secrets sealed.Keys

	mu sync.Mutex
	// sending counts the deliveries under way to each endpoint.
	sending map[string]int
	// resting holds the endpoints that did not answer, and until when they
	// are left alone.
	resting map[string]time.Time
}

// NewWorker returns a Worker.
func NewWorker(pool *pgxpool.Pool, log *slog.Logger, opts Options) *Worker {
	return &Worker{
		pool: pool, client: newClient(opts.AllowPrivateTargets), log: log, secrets: opts.Secrets,
		sending: map[string]int{}, resting: map[string]time.Time{},
	}
}

// signingSecret returns an endpoint's secret as the customer holds it.
func (w *Worker) signingSecret(ep store.WebhookEndpoint) (string, error) {
	if !sealed.IsSealed(ep.Secret) {
		// Stored before secrets were sealed; SealSecrets replaces it.
		return ep.Secret, nil
	}
	return w.secrets.Open(ep.Secret, ep.ID)
}

// SealSecrets re-seals every signing secret not sealed with the current
// key: plain text from before sealing existed, and values sealed with a
// key that is being rotated out. It reports how many it replaced. Run it
// when a worker starts; it is safe to run from several at once.
func (w *Worker) SealSecrets(ctx context.Context) (int, error) {
	q := store.New(w.pool)
	total := 0
	for {
		rows, err := q.ListWebhookSecretsToSeal(ctx, w.secrets.CurrentPrefix())
		if err != nil {
			return total, fmt.Errorf("webhook: list secrets to seal: %w", err)
		}
		done := 0
		for _, row := range rows {
			secret, err := w.signingSecret(store.WebhookEndpoint{ID: row.ID, Secret: row.Secret})
			if err != nil {
				// Sealed with a key that is no longer configured. Nothing
				// here can recover it; say so and leave the row alone.
				w.log.ErrorContext(ctx, "webhook secret cannot be opened with any configured key", "endpoint_id", row.ID)
				continue
			}
			stored, err := w.secrets.Seal(secret, row.ID)
			if err != nil {
				return total, fmt.Errorf("webhook: seal secret: %w", err)
			}
			if err := q.SetWebhookSecret(ctx, store.SetWebhookSecretParams{ID: row.ID, Secret: stored, Was: row.Secret}); err != nil {
				return total, fmt.Errorf("webhook: store sealed secret: %w", err)
			}
			done++
		}
		total += done
		// Stop when the list is exhausted, or when nothing in a full page
		// could be sealed and asking again would return the same rows.
		if len(rows) < 500 || done == 0 {
			return total, nil
		}
	}
}

// RunOnce dispatches a batch of new events, then attempts deliveries one
// after another until none it may attempt is due, and reports how many of
// each it handled. The worker process runs Dispatch and DeliverNext in
// loops of their own instead.
func (w *Worker) RunOnce(ctx context.Context) (dispatched, attempted int, err error) {
	if dispatched, err = w.Dispatch(ctx); err != nil {
		return dispatched, 0, err
	}
	for {
		n, err := w.DeliverNext(ctx)
		if err != nil || n == 0 {
			return dispatched, attempted, err
		}
		attempted += n
	}
}

// Dispatch creates one delivery per matching endpoint for each of a batch
// of new events, and reports how many events that was.
func (w *Worker) Dispatch(ctx context.Context) (int, error) {
	tx, err := w.pool.Begin(ctx)
	if err != nil {
		return 0, fmt.Errorf("webhook: begin: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
	q := store.New(tx)

	events, err := q.ClaimUndispatchedEvents(ctx, dispatchBatch)
	if err != nil {
		return 0, fmt.Errorf("webhook: claim events: %w", err)
	}
	for _, e := range events {
		endpoints, err := q.ListEndpointsForEvent(ctx, store.ListEndpointsForEventParams{ProjectID: e.ProjectID, Mode: e.Mode, Type: e.Type})
		if err != nil {
			return 0, fmt.Errorf("webhook: match endpoints: %w", err)
		}
		for _, ep := range endpoints {
			if err := q.CreateWebhookDelivery(ctx, store.CreateWebhookDeliveryParams{ID: id.New("whd"), EventID: e.ID, EndpointID: ep.ID}); err != nil {
				return 0, fmt.Errorf("webhook: create delivery: %w", err)
			}
		}
		if err := q.MarkEventDispatched(ctx, e.ID); err != nil {
			return 0, fmt.Errorf("webhook: mark dispatched: %w", err)
		}
	}
	return len(events), tx.Commit(ctx)
}

// DeliverNext claims the delivery that has waited longest and attempts it,
// and reports how many deliveries it claimed: one, or none when nothing is
// due. Run it from several loops at once to make several deliveries at
// once; between them they send at most perEndpoint to one endpoint, and
// none to an endpoint that has just failed to answer.
//
// ctx ending tells it to stop, as a deploy does. It claims nothing more
// and finishes the delivery it has claimed.
func (w *Worker) DeliverNext(ctx context.Context) (int, error) {
	q := store.New(w.pool)
	d, err := q.ClaimDueWebhookDelivery(ctx, store.ClaimDueWebhookDeliveryParams{
		Lease: pgtype.Interval{Microseconds: lease.Microseconds(), Valid: true}, Skip: w.unavailable(),
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("webhook: claim delivery: %w", err)
	}
	// From here ctx no longer ends when the worker is told to stop. A
	// request abandoned half way leaves nobody knowing whether the endpoint
	// received it, and the next worker would send it again.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), deliveryTimeout)
	defer cancel()
	if !w.begin(d.EndpointID) {
		// Another loop claimed one for the same endpoint at the same
		// moment and took its last place.
		if err := q.ReleaseWebhookDelivery(ctx, d.ID); err != nil {
			return 1, fmt.Errorf("webhook: release delivery: %w", err)
		}
		return 1, nil
	}
	defer w.end(d.EndpointID)
	if err := w.attempt(ctx, q, d); err != nil {
		// The lease will lapse and the delivery will be retried.
		w.log.ErrorContext(ctx, "webhook delivery bookkeeping failed", "delivery_id", d.ID, "error", err)
	}
	return 1, nil
}

// unavailable lists the endpoints that must not be sent to right now:
// those with perEndpoint deliveries under way, and those that are resting.
func (w *Worker) unavailable() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	skip := []string{}
	for endpointID, n := range w.sending {
		if n >= perEndpoint {
			skip = append(skip, endpointID)
		}
	}
	now := time.Now()
	for endpointID, until := range w.resting {
		if now.After(until) {
			delete(w.resting, endpointID)
			continue
		}
		if w.sending[endpointID] < perEndpoint {
			skip = append(skip, endpointID)
		}
	}
	return skip
}

// begin takes a place among the deliveries under way to an endpoint, and
// reports false when they are all taken.
func (w *Worker) begin(endpointID string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.sending[endpointID] >= perEndpoint {
		return false
	}
	w.sending[endpointID]++
	return true
}

// end gives the place back.
func (w *Worker) end(endpointID string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.sending[endpointID]--; w.sending[endpointID] == 0 {
		delete(w.sending, endpointID)
	}
}

// letRest leaves an endpoint that did not answer alone for a while.
func (w *Worker) letRest(endpointID string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.resting[endpointID] = time.Now().Add(rest)
}

// attempt makes one delivery attempt and records its outcome.
func (w *Worker) attempt(ctx context.Context, q *store.Queries, d store.WebhookDelivery) error {
	t, err := q.GetWebhookDeliveryTarget(ctx, d.ID)
	if err != nil {
		return err
	}
	ep := t.WebhookEndpoint
	if ep.DeletedAt != nil || ep.Status != "enabled" {
		return q.CompleteWebhookDelivery(ctx, store.CompleteWebhookDeliveryParams{ID: d.ID, Status: "failed", LastError: ptr("endpoint_removed_or_disabled")})
	}

	status, failure := w.post(ctx, ep, t.Event)
	if failure == "timeout" || failure == "connection_failed" {
		w.letRest(ep.ID)
	}
	var code *int32
	if status != 0 {
		c := int32(status) //nolint:gosec // an HTTP status code
		code = &c
	}
	switch {
	case failure == "":
		return q.CompleteWebhookDelivery(ctx, store.CompleteWebhookDeliveryParams{ID: d.ID, Status: "succeeded", LastResponseStatus: code})
	case status == http.StatusGone:
		// 410 is the receiver saying this endpoint is gone for good.
		if err := q.DisableWebhookEndpoint(ctx, store.DisableWebhookEndpointParams{ID: ep.ID, DisabledReason: ptr("endpoint_returned_410")}); err != nil {
			return err
		}
		return q.CompleteWebhookDelivery(ctx, store.CompleteWebhookDeliveryParams{ID: d.ID, Status: "failed", LastResponseStatus: code, LastError: &failure})
	case int(d.Attempts) >= MaxAttempts:
		return q.CompleteWebhookDelivery(ctx, store.CompleteWebhookDeliveryParams{ID: d.ID, Status: "failed", LastResponseStatus: code, LastError: &failure})
	}
	// Every other failure is retried, 4xx included: a bad deploy that
	// returns 401 or 404 for an hour should not lose events for good.
	delay := retryDelays[d.Attempts-1]
	delay += time.Duration(rand.Int64N(int64(delay)/10 + 1)) //nolint:gosec // jitter, not security
	return q.RescheduleWebhookDelivery(ctx, store.RescheduleWebhookDeliveryParams{
		ID: d.ID, RetryIn: pgtype.Interval{Microseconds: delay.Microseconds(), Valid: true},
		LastResponseStatus: code, LastError: &failure,
	})
}

// post sends one signed request. It returns the HTTP status, or zero if
// there was none, and a short failure category that is empty on success.
// Response bodies are never stored or logged.
func (w *Worker) post(ctx context.Context, ep store.WebhookEndpoint, e store.Event) (status int, failure string) {
	body, err := json.Marshal(PayloadOf(e))
	if err != nil {
		return 0, "encoding_failed"
	}
	now := time.Now()
	secret, err := w.signingSecret(ep)
	if err != nil {
		return 0, "signing_failed"
	}
	signature, err := Sign(secret, e.ID, now, body)
	if err != nil {
		return 0, "signing_failed"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, ep.Url, bytes.NewReader(body))
	if err != nil {
		return 0, "invalid_url"
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "Twixt-Webhooks/1.0")
	req.Header.Set(HeaderID, e.ID)
	req.Header.Set(HeaderTimestamp, fmt.Sprintf("%d", now.Unix()))
	req.Header.Set(HeaderSignature, signature)

	res, err := w.client.Do(req)
	if err != nil {
		var netErr net.Error
		switch {
		case errors.Is(err, errBlockedAddress):
			return 0, "blocked_address"
		case errors.As(err, &netErr) && netErr.Timeout():
			return 0, "timeout"
		}
		return 0, "connection_failed"
	}
	defer res.Body.Close()                                       //nolint:errcheck // nothing to do if close fails
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 64<<10)) // let the connection be reused
	if res.StatusCode >= 200 && res.StatusCode < 300 {
		return res.StatusCode, ""
	}
	return res.StatusCode, fmt.Sprintf("http_%d", res.StatusCode)
}

func ptr(s string) *string { return &s }
