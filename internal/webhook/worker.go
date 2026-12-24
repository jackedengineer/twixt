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
	lease       = 2 * time.Minute
	batchSize   = 50
	concurrency = 8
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
}

// NewWorker returns a Worker.
func NewWorker(pool *pgxpool.Pool, log *slog.Logger, opts Options) *Worker {
	return &Worker{pool: pool, client: newClient(opts.AllowPrivateTargets), log: log, secrets: opts.Secrets}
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

// RunOnce dispatches new events and attempts every delivery that is due,
// and reports how many of each it handled.
func (w *Worker) RunOnce(ctx context.Context) (dispatched, attempted int, err error) {
	if dispatched, err = w.dispatch(ctx); err != nil {
		return dispatched, 0, err
	}
	attempted, err = w.deliver(ctx)
	return dispatched, attempted, err
}

// dispatch creates one delivery per matching endpoint for each new event.
func (w *Worker) dispatch(ctx context.Context) (int, error) {
	tx, err := w.pool.Begin(ctx)
	if err != nil {
		return 0, fmt.Errorf("webhook: begin: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
	q := store.New(tx)

	events, err := q.ClaimUndispatchedEvents(ctx, batchSize)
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

// deliver claims the deliveries that are due and attempts each one.
func (w *Worker) deliver(ctx context.Context) (int, error) {
	q := store.New(w.pool)
	claimed, err := q.ClaimDueWebhookDeliveries(ctx, store.ClaimDueWebhookDeliveriesParams{
		Lease: pgtype.Interval{Microseconds: lease.Microseconds(), Valid: true}, Batch: batchSize,
	})
	if err != nil {
		return 0, fmt.Errorf("webhook: claim deliveries: %w", err)
	}
	sem := make(chan struct{}, concurrency)
	var wg sync.WaitGroup
	for _, d := range claimed {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			if err := w.attempt(ctx, q, d); err != nil {
				// The lease will lapse and the delivery will be retried.
				w.log.ErrorContext(ctx, "webhook delivery bookkeeping failed", "delivery_id", d.ID, "error", err)
			}
		}()
	}
	wg.Wait()
	return len(claimed), nil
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

// Run calls RunOnce, and each of the extra jobs, every interval until ctx
// is done. Errors are logged and the loop continues: a worker that exits on
// a transient database error delivers nothing at all.
func (w *Worker) Run(ctx context.Context, interval time.Duration, jobs ...func(context.Context) error) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		for _, job := range jobs {
			if err := job(ctx); err != nil && ctx.Err() == nil {
				w.log.ErrorContext(ctx, "worker job failed", "error", err)
			}
		}
		if _, _, err := w.RunOnce(ctx); err != nil && ctx.Err() == nil {
			w.log.ErrorContext(ctx, "webhook run failed", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func ptr(s string) *string { return &s }
