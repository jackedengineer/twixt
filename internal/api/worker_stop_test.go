package api_test

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackedengineer/twixt/internal/email"
	"github.com/jackedengineer/twixt/internal/verify"
	"github.com/jackedengineer/twixt/internal/webhook"
)

// A deploy stops the worker and starts another. Whatever the first was in
// the middle of sending must reach its recipient once, not twice.

// stopping is a mail provider that has a message in hand when the worker
// is told to stop. Like a real client, it abandons a request whose context
// has ended, and then nobody knows whether the provider took the message.
type stopping struct {
	stop  context.CancelFunc
	mu    sync.Mutex
	tried map[string]int // how many times each message was offered
}

func (p *stopping) Send(ctx context.Context, m email.Message) (string, error) {
	p.mu.Lock()
	if p.tried == nil {
		p.tried = map[string]int{}
	}
	p.tried[m.ID]++
	p.mu.Unlock()
	p.stop()
	if err := ctx.Err(); err != nil {
		return "", err
	}
	return "prov-" + m.ID, nil
}

// lapse ends every claim on a row, as the time a stopped worker's claims
// last would.
func (c *client) lapse(table, id string) {
	c.exec("UPDATE "+table+" SET leased_until = now() - interval '1 second' WHERE id = $1 AND leased_until IS NOT NULL", id)
}

func TestAnEmailBeingSentWhenTheWorkerStopsIsRecordedAndNotSentAgain(t *testing.T) {
	c := liveClient(t, 1)
	c.deliver(&provider{}) // what earlier tests left queued
	emailID := c.mustSend(welcome(nil))

	ctx, stop := context.WithCancel(context.Background())
	first := &stopping{stop: stop}
	if _, err := email.NewDeliverer(c.pool, first, slog.New(slog.DiscardHandler)).RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	c.do(http.MethodGet, "/v1/emails/"+emailID, nil).want(t, http.StatusOK, "status", "sent")
	c.wantBalance("0.95", "0.00", "0.05")

	c.lapse("emails", emailID)
	next := &provider{}
	c.deliver(next)
	if first.tried[emailID] != 1 || next.tried[emailID] != 0 {
		t.Fatalf("offered %d times by the worker that stopped and %d by the next, want 1 and 0", first.tried[emailID], next.tried[emailID])
	}
}

// The worker sends a few at a time. Those it had claimed and not begun are
// for the next worker, at once: nobody should wait for a claim to lapse.
func TestEmailsNotBegunWhenTheWorkerStopsAreSentByTheNextAtOnce(t *testing.T) {
	c := liveClient(t, 1)
	c.deliver(&provider{})
	var ids []string
	for range 12 {
		ids = append(ids, c.mustSend(welcome(nil)))
	}

	ctx, stop := context.WithCancel(context.Background())
	first := &stopping{stop: stop}
	if _, err := email.NewDeliverer(c.pool, first, slog.New(slog.DiscardHandler)).RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	next := &provider{}
	c.deliver(next)
	left := 0
	for _, emailID := range ids {
		if n := first.tried[emailID] + next.tried[emailID]; n != 1 {
			t.Fatalf("%s was offered %d times, want 1", emailID, n)
		}
		left += next.tried[emailID]
	}
	if left == 0 {
		t.Fatal("the worker that was told to stop began every email it had claimed")
	}
	c.wantBalance("0.40", "0.00", "0.60")
}

func TestACodeBeingSentWhenTheWorkerStopsIsRecordedAndNotSentAgain(t *testing.T) {
	c := liveClient(t, 1)
	c.sendCodes(&provider{})
	r := c.create(emailTo(someone()))
	r.want(t, http.StatusCreated)
	verID, attID := r.body["id"].(string), attemptID(r, 0)

	ctx, stop := context.WithCancel(context.Background())
	first := &stopping{stop: stop}
	if _, err := verify.NewDeliverer(c.pool, first, verifyOptions, codesFrom, slog.New(slog.DiscardHandler)).RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	c.get(verID).want(t, http.StatusOK, "status", "pending", "attempts.0.status", "sent")
	c.wantBalance("0.96", "0.00", "0.04")

	c.lapse("verification_attempts", attID)
	next := &provider{}
	c.sendCodes(next)
	if first.tried[attID] != 1 || next.tried[attID] != 0 {
		t.Fatalf("offered %d times by the worker that stopped and %d by the next, want 1 and 0", first.tried[attID], next.tried[attID])
	}
}

// Someone is waiting at a form for each of these.
func TestCodesNotBegunWhenTheWorkerStopsAreSentByTheNextAtOnce(t *testing.T) {
	c := liveClient(t, 1)
	c.sendCodes(&provider{})
	var ids []string
	for range 12 {
		r := c.create(emailTo(someone()))
		r.want(t, http.StatusCreated)
		ids = append(ids, attemptID(r, 0))
	}

	ctx, stop := context.WithCancel(context.Background())
	first := &stopping{stop: stop}
	if _, err := verify.NewDeliverer(c.pool, first, verifyOptions, codesFrom, slog.New(slog.DiscardHandler)).RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	next := &provider{}
	c.sendCodes(next)
	left := 0
	for _, attID := range ids {
		if n := first.tried[attID] + next.tried[attID]; n != 1 {
			t.Fatalf("%s was offered %d times, want 1", attID, n)
		}
		left += next.tried[attID]
	}
	if left == 0 {
		t.Fatal("the worker that was told to stop began every code it had claimed")
	}
	c.wantBalance("0.52", "0.00", "0.48")
}

func TestAWebhookBeingDeliveredWhenTheWorkerStopsIsRecordedAndNotSentAgain(t *testing.T) {
	c := newClient(t)
	ctx, stop := context.WithCancel(context.Background())
	var requests atomic.Int32
	rcv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		stop() // the worker is told to stop with this request open
		// A worker that abandons the request does so now, before the answer.
		select {
		case <-r.Context().Done():
		case <-time.After(50 * time.Millisecond):
		}
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(rcv.Close)
	c.mustAddEndpoint(rcv.URL)
	id := c.mustCreate(phoneOnly("+910000000003")) // one event: blocked

	w := webhook.NewWorker(c.pool, slog.New(slog.DiscardHandler), local)
	for {
		n, err := w.Dispatch(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if n == 0 {
			break
		}
	}
	// Deliveries other tests left may come first.
	for range 200 {
		if n, _ := w.DeliverNext(ctx); n == 0 || ctx.Err() != nil {
			break
		}
	}
	if d := c.deliveryOf(id); d["status"] != "succeeded" || d["attempts"] != 1.0 {
		t.Fatalf("after the worker stopped: %v", d)
	}

	c.sql(`UPDATE webhook_deliveries SET next_attempt_at = now() WHERE status = 'pending' AND event_id IN (SELECT id FROM events WHERE object_id = $1)`, id)
	c.runWorker(local)
	if n := requests.Load(); n != 1 {
		t.Fatalf("the endpoint received the event %d times, want 1", n)
	}
}
