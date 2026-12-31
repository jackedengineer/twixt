package api_test

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackedengineer/twixt/internal/apikey"
	"github.com/jackedengineer/twixt/internal/sealed"
	"github.com/jackedengineer/twixt/internal/verify"
	"github.com/jackedengineer/twixt/internal/webhook"
)

// receiver is a customer's webhook endpoint.
type receiver struct {
	*httptest.Server
	mu       sync.Mutex
	status   int
	requests []received
}

type received struct {
	header http.Header
	body   []byte
}

func newReceiver(t *testing.T) *receiver {
	r := &receiver{status: http.StatusOK}
	r.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		body, _ := io.ReadAll(req.Body)
		r.mu.Lock()
		defer r.mu.Unlock()
		r.requests = append(r.requests, received{header: req.Header.Clone(), body: body})
		w.WriteHeader(r.status)
	}))
	t.Cleanup(r.Close)
	return r
}

func (r *receiver) respond(status int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.status = status
}

func (r *receiver) got() []received {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]received(nil), r.requests...)
}

// runWorker runs the webhook worker until it has nothing left to do.
func (c *client) runWorker(opts webhook.Options) {
	c.t.Helper()
	w := webhook.NewWorker(c.pool, slog.New(slog.DiscardHandler), opts)
	for range 200 {
		dispatched, attempted, err := w.RunOnce(context.Background())
		if err != nil {
			c.t.Fatal(err)
		}
		if dispatched == 0 && attempted == 0 {
			return
		}
	}
	c.t.Fatal("the worker never ran out of work")
}

// testKeys seals signing secrets in tests; the server and every worker a
// test starts share them, as the API and worker processes do.
var testKeys = mustKeys("QUFBQUFBQUFBQUFBQUFBQUFBQUFBQUFBQUFBQUFBQUE=")

func mustKeys(list string) sealed.Keys {
	k, err := sealed.ParseKeys(list)
	if err != nil {
		panic(err)
	}
	return k
}

var local = webhook.Options{AllowPrivateTargets: true, Secrets: testKeys}

func (c *client) addEndpoint(body obj) reply {
	return c.do(http.MethodPost, "/v1/webhook_endpoints", body)
}

// mustAddEndpoint returns the new endpoint's id and secret.
func (c *client) mustAddEndpoint(url string, events ...string) (id, secret string) {
	c.t.Helper()
	body := obj{"url": url}
	if len(events) > 0 {
		body["events"] = events
	}
	r := c.addEndpoint(body)
	if r.status != http.StatusCreated {
		c.t.Fatalf("create endpoint = %d %s", r.status, r.raw)
	}
	return r.body["id"].(string), r.body["secret"].(string)
}

func (c *client) events(query string) reply { return c.do(http.MethodGet, "/v1/events"+query, nil) }

func typesOf(r reply) string {
	var types []string
	for _, e := range r.body["data"].([]any) {
		types = append(types, e.(map[string]any)["type"].(string))
	}
	return strings.Join(types, " ")
}

func TestWebhookEndpointLifecycle(t *testing.T) {
	c := newClient(t)
	r := c.addEndpoint(obj{"url": "https://example.com/hooks", "events": []string{"verification.verified"}, "description": "signup"})
	r.want(t, http.StatusCreated, "object", "webhook_endpoint", "mode", "test", "url", "https://example.com/hooks",
		"status", "enabled", "description", "signup")
	id, secret := r.body["id"].(string), r.body["secret"].(string)
	if !strings.HasPrefix(id, "whe_") || !strings.HasPrefix(secret, "whsec_") {
		t.Fatalf("id = %q, secret prefix wrong or missing", id)
	}

	// The secret is shown once, at creation.
	got := c.do(http.MethodGet, "/v1/webhook_endpoints/"+id, nil)
	got.want(t, http.StatusOK, "id", id)
	list := c.do(http.MethodGet, "/v1/webhook_endpoints", nil)
	list.want(t, http.StatusOK, "object", "list")
	if strings.Contains(got.raw, "whsec_") || strings.Contains(list.raw, "whsec_") {
		t.Fatal("the signing secret was returned after creation")
	}
	if at(list.body, "data", 0, "id") != id {
		t.Fatalf("list = %s", list.raw)
	}

	c.do(http.MethodDelete, "/v1/webhook_endpoints/"+id, nil).want(t, http.StatusOK, "deleted", true)
	c.do(http.MethodGet, "/v1/webhook_endpoints/"+id, nil).want(t, http.StatusNotFound, "error.code", "webhook_endpoint_not_found")
	c.do(http.MethodDelete, "/v1/webhook_endpoints/"+id, nil).want(t, http.StatusNotFound, "error.code", "webhook_endpoint_not_found")
}

func TestInvalidWebhookEndpointsSayWhatToFix(t *testing.T) {
	c := newClient(t)
	for name, tc := range map[string]struct {
		body        obj
		code, param string
	}{
		"no url":          {obj{}, "parameter_missing", "url"},
		"not a url":       {obj{"url": "example.com/hook"}, "parameter_invalid", "url"},
		"credentials":     {obj{"url": "https://u:p@example.com/hook"}, "parameter_invalid", "url"},
		"unknown event":   {obj{"url": "https://example.com", "events": []string{"verification.done"}}, "parameter_invalid", "events[0]"},
		"duplicate event": {obj{"url": "https://example.com", "events": []string{"email.sent", "email.sent"}}, "parameter_invalid", "events[1]"},
		"unknown field":   {obj{"url": "https://example.com", "secret": "mine"}, "parameter_unknown", "secret"},
	} {
		r := c.addEndpoint(tc.body)
		if r.status != http.StatusBadRequest && r.status != http.StatusUnprocessableEntity {
			t.Errorf("%s: status = %d %s", name, r.status, r.raw)
			continue
		}
		if at(r.body, "error", "code") != tc.code || at(r.body, "error", "param") != tc.param || at(r.body, "error", "suggestion") == "" {
			t.Errorf("%s: error = %s", name, r.raw)
		}
	}
}

func TestAProjectCanHaveTenEndpoints(t *testing.T) {
	c := newClient(t)
	for range webhook.MaxEndpoints {
		c.mustAddEndpoint("https://example.com/hook")
	}
	c.addEndpoint(obj{"url": "https://example.com/hook"}).
		want(t, http.StatusConflict, "error.type", "conflict_error", "error.code", "webhook_endpoint_limit_reached")
}

func TestEveryStateChangeIsRecordedAsAnEvent(t *testing.T) {
	c := newClient(t)
	id := c.mustCreate(phoneOnly(realPhone))
	c.check(id, "000000").want(t, http.StatusOK, "valid", false)
	c.check(id, phoneCode).want(t, http.StatusOK, "valid", true)

	r := c.events("?object_id=" + id)
	r.want(t, http.StatusOK, "object", "list", "has_more", false)
	if got := typesOf(r); got != "verification.verified verification.created" {
		t.Fatalf("events = %q", got)
	}
	// Newest first; sequence orders an object's events.
	verified := at(r.body, "data", 0).(map[string]any)
	if verified["sequence"] != 2.0 || at(r.body, "data", 1, "sequence") != 1.0 {
		t.Fatalf("sequences wrong: %s", r.raw)
	}
	// The snapshot is the object as it stood at that moment.
	if at(verified, "data", "id") != id || at(verified, "data", "status") != "verified" || at(r.body, "data", 1, "data", "status") != "pending" {
		t.Fatalf("snapshots wrong: %s", r.raw)
	}
	if strings.Contains(r.raw, `"code"`) {
		t.Fatal("an event carries the verification code")
	}

	one := c.do(http.MethodGet, "/v1/events/"+verified["id"].(string), nil)
	one.want(t, http.StatusOK, "object", "event", "type", "verification.verified", "mode", "test")

	c.events("?type=verification.created&object_id="+id).want(t, http.StatusOK)
	c.events("?type=nonsense").want(t, http.StatusBadRequest, "error.param", "type")
}

func TestEventsForEachEnding(t *testing.T) {
	c := newClient(t)

	blocked := c.mustCreate(phoneOnly("+910000000003"))
	if got := typesOf(c.events("?object_id=" + blocked)); got != "verification.blocked" {
		t.Errorf("blocked: events = %q", got)
	}

	undeliverable := c.mustCreate(phoneOnly("+910000000001"))
	if got := typesOf(c.events("?object_id=" + undeliverable)); got != "verification.failed verification.created" {
		t.Errorf("undeliverable: events = %q", got)
	}

	canceled := c.mustCreate(phoneOnly("+919876500001"))
	c.do(http.MethodPost, "/v1/verifications/"+canceled+"/cancel", nil).want(t, http.StatusOK)
	c.do(http.MethodPost, "/v1/verifications/"+canceled+"/cancel", nil).want(t, http.StatusOK) // again: no second event
	if got := typesOf(c.events("?object_id=" + canceled)); got != "verification.canceled verification.created" {
		t.Errorf("canceled: events = %q", got)
	}

	exhausted := c.mustCreate(phoneOnly("+919876500002"))
	for range 5 {
		c.check(exhausted, "000000")
	}
	if got := typesOf(c.events("?object_id=" + exhausted)); got != "verification.failed verification.created" {
		t.Errorf("exhausted: events = %q", got)
	}

	// Nobody asks about this one again; the worker's sweep expires it.
	expired := c.mustCreate(phoneOnly("+919876500003"))
	c.sql(`UPDATE verifications SET expires_at = now() - interval '1 second' WHERE id = $1`, expired)
	if _, err := verify.New(c.pool, verifyOptions).ExpireDue(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := typesOf(c.events("?object_id=" + expired)); got != "verification.expired verification.created" {
		t.Errorf("expired: events = %q", got)
	}

	mail := c.mustSend(welcome(obj{"to": []string{"asha@example.com", "undeliverable@twixt.test"}}))
	r := c.events("?object_id=" + mail)
	if got := typesOf(r); got != "email.bounced email.delivered email.sent" {
		t.Errorf("email: events = %q", got)
	}
	if at(r.body, "data", 0, "data", "status") != "bounced" || at(r.body, "data", 2, "data", "status") != "sent" {
		t.Errorf("email snapshots wrong: %s", r.raw)
	}
}

func TestOneProjectCannotSeeAnothersEventsOrEndpoints(t *testing.T) {
	a := newClient(t)
	b := a.another(apikey.Test)
	id := a.mustCreate(phoneOnly(realPhone))
	endpoint, _ := a.mustAddEndpoint("https://example.com/hook")
	eventID := at(a.events("?object_id="+id).body, "data", 0, "id").(string)

	b.do(http.MethodGet, "/v1/events/"+eventID, nil).want(t, http.StatusNotFound, "error.code", "event_not_found")
	if r := b.events("?object_id=" + id); len(r.body["data"].([]any)) != 0 {
		t.Fatalf("another project listed the events: %s", r.raw)
	}
	b.events("?starting_after="+eventID).want(t, http.StatusBadRequest, "error.param", "starting_after")
	b.do(http.MethodGet, "/v1/webhook_endpoints/"+endpoint, nil).want(t, http.StatusNotFound)
	b.do(http.MethodDelete, "/v1/webhook_endpoints/"+endpoint, nil).want(t, http.StatusNotFound)
	if r := b.do(http.MethodGet, "/v1/webhook_endpoints", nil); len(r.body["data"].([]any)) != 0 {
		t.Fatalf("another project listed the endpoints: %s", r.raw)
	}
	a.do(http.MethodGet, "/v1/webhook_endpoints/"+endpoint, nil).want(t, http.StatusOK)
}

func TestEventsAreDeliveredSignedToSubscribedEndpoints(t *testing.T) {
	c := newClient(t)
	all, verifiedOnly, other := newReceiver(t), newReceiver(t), newReceiver(t)
	_, secret := c.mustAddEndpoint(all.URL)
	c.mustAddEndpoint(verifiedOnly.URL, "verification.verified")
	c.another(apikey.Test).mustAddEndpoint(other.URL) // a different project

	id := c.mustCreate(phoneOnly(realPhone))
	c.check(id, phoneCode).want(t, http.StatusOK, "valid", true)
	c.runWorker(local)

	if n := len(all.got()); n != 2 {
		t.Fatalf("the catch-all endpoint got %d deliveries, want 2", n)
	}
	if n := len(verifiedOnly.got()); n != 1 {
		t.Fatalf("the filtered endpoint got %d deliveries, want 1", n)
	}
	if n := len(other.got()); n != 0 {
		t.Fatalf("another project's endpoint got %d deliveries", n)
	}

	for _, req := range all.got() {
		eventID := req.header.Get(webhook.HeaderID)
		ts, err := strconv.ParseInt(req.header.Get(webhook.HeaderTimestamp), 10, 64)
		if err != nil || time.Since(time.Unix(ts, 0)) > time.Minute {
			t.Fatalf("timestamp header = %q", req.header.Get(webhook.HeaderTimestamp))
		}
		want, _ := webhook.Sign(secret, eventID, time.Unix(ts, 0), req.body)
		if got := req.header.Get(webhook.HeaderSignature); got != want {
			t.Fatalf("signature = %q, want %q", got, want)
		}
		// The body is the event exactly as the API returns it, minus deliveries.
		if !strings.Contains(string(req.body), `"id":"`+eventID+`"`) || !strings.Contains(string(req.body), `"object":"event"`) {
			t.Fatalf("body = %s", req.body)
		}
	}

	r := c.events("?type=verification.verified&object_id=" + id)
	deliveries := at(r.body, "data", 0, "deliveries").([]any)
	if len(deliveries) != 2 {
		t.Fatalf("deliveries = %s", r.raw)
	}
	for _, d := range deliveries {
		d := d.(map[string]any)
		if d["status"] != "succeeded" || d["attempts"] != 1.0 || d["last_response_status"] != 200.0 || d["next_attempt_at"] != nil {
			t.Fatalf("delivery = %v", d)
		}
	}

	// Running again delivers nothing twice.
	c.runWorker(local)
	if n := len(all.got()); n != 2 {
		t.Fatalf("deliveries were repeated: %d", n)
	}
}

func (c *client) deliveryOf(objectID string) map[string]any {
	c.t.Helper()
	r := c.events("?object_id=" + objectID)
	return at(r.body, "data", 0, "deliveries", 0).(map[string]any)
}

func TestAFailedDeliveryIsRetried(t *testing.T) {
	c := newClient(t)
	rcv := newReceiver(t)
	rcv.respond(http.StatusNotFound) // even a 4xx is retried
	c.mustAddEndpoint(rcv.URL)
	id := c.mustCreate(phoneOnly("+910000000003")) // one event: blocked

	c.runWorker(local)
	d := c.deliveryOf(id)
	if d["status"] != "pending" || d["attempts"] != 1.0 || d["last_error"] != "http_404" || d["next_attempt_at"] == nil {
		t.Fatalf("after a failure: %v", d)
	}
	next, _ := time.Parse(time.RFC3339Nano, d["next_attempt_at"].(string))
	if wait := time.Until(next); wait < 3*time.Second || wait > 10*time.Second {
		t.Fatalf("first retry in %s, want about 5 seconds", wait)
	}

	// Not due yet: nothing is sent.
	c.runWorker(local)
	if n := len(rcv.got()); n != 1 {
		t.Fatalf("retried before it was due: %d requests", n)
	}

	rcv.respond(http.StatusOK)
	c.sql(`UPDATE webhook_deliveries SET next_attempt_at = now() WHERE id = $1`, d["id"])
	c.runWorker(local)
	d = c.deliveryOf(id)
	if d["status"] != "succeeded" || d["attempts"] != 2.0 || len(rcv.got()) != 2 {
		t.Fatalf("after the retry: %v", d)
	}
	// A retry is the same event with the same id, so receivers can deduplicate.
	if a, b := rcv.got()[0].header.Get(webhook.HeaderID), rcv.got()[1].header.Get(webhook.HeaderID); a != b {
		t.Fatalf("retry changed the id: %s then %s", a, b)
	}
}

// An endpoint that is not there must not have its whole backlog tried, one
// failed connection after another: after the first, it is left alone.
func TestAnEndpointThatDoesNotAnswerIsLeftAloneForAWhile(t *testing.T) {
	c := newClient(t)
	gone := newReceiver(t)
	gone.Close() // nothing listens here any more
	c.mustAddEndpoint(gone.URL)
	ids := []string{
		c.mustCreate(phoneOnly("+910000000003")), c.mustCreate(phoneOnly("+910000000003")), c.mustCreate(phoneOnly("+910000000003")),
	}
	c.runWorker(local)
	tried := 0
	for _, id := range ids {
		d := c.deliveryOf(id)
		if d["status"] != "pending" {
			t.Fatalf("delivery = %v", d)
		}
		if d["attempts"] == 1.0 && d["last_error"] == "connection_failed" {
			tried++
		} else if d["attempts"] != 0.0 {
			t.Fatalf("delivery = %v", d)
		}
	}
	if tried != 1 {
		t.Fatalf("%d of 3 deliveries were tried against an endpoint that does not answer, want 1", tried)
	}
}

// One customer's endpoint that accepts requests and never answers must not
// take every sender: the rest keep delivering to everybody else.
func TestAStuckEndpointDoesNotHoldUpOtherDeliveries(t *testing.T) {
	c := newClient(t)
	var mu sync.Mutex
	inside, most := 0, 0
	release := make(chan struct{})
	stuck := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		mu.Lock()
		inside++
		most = max(most, inside)
		mu.Unlock()
		<-release
		mu.Lock()
		inside--
		mu.Unlock()
	}))
	defer stuck.Close()
	defer close(release)
	healthy := newReceiver(t)
	c.mustAddEndpoint(stuck.URL)
	c.mustAddEndpoint(healthy.URL)
	for range 6 {
		c.mustCreate(phoneOnly("+910000000003")) // one event each, so six deliveries to each endpoint
	}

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
	ctx, cancel := context.WithCancel(context.Background())
	var senders sync.WaitGroup
	for range webhook.Senders {
		senders.Go(func() {
			for ctx.Err() == nil {
				if n, _ := w.DeliverNext(ctx); n == 0 {
					time.Sleep(5 * time.Millisecond)
				}
			}
		})
	}
	defer senders.Wait()
	defer cancel()

	for deadline := time.Now().Add(5 * time.Second); len(healthy.got()) < 6; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("the healthy endpoint received %d of 6 while another was stuck", len(healthy.got()))
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if most == 0 || most > 2 {
		t.Fatalf("%d requests were open to the stuck endpoint at once, want 1 or 2", most)
	}
}

func TestADeliveryFailsForGoodAfterTheLastAttempt(t *testing.T) {
	c := newClient(t)
	rcv := newReceiver(t)
	rcv.respond(http.StatusInternalServerError)
	c.mustAddEndpoint(rcv.URL)
	id := c.mustCreate(phoneOnly("+910000000003"))
	c.runWorker(local)

	d := c.deliveryOf(id)
	c.sql(`UPDATE webhook_deliveries SET attempts = $2, next_attempt_at = now() WHERE id = $1`, d["id"], webhook.MaxAttempts-1)
	c.runWorker(local)
	d = c.deliveryOf(id)
	if d["status"] != "failed" || d["attempts"] != float64(webhook.MaxAttempts) || d["last_error"] != "http_500" || d["completed_at"] == nil {
		t.Fatalf("after the last attempt: %v", d)
	}
}

func TestA410DisablesTheEndpoint(t *testing.T) {
	c := newClient(t)
	rcv := newReceiver(t)
	rcv.respond(http.StatusGone)
	endpoint, _ := c.mustAddEndpoint(rcv.URL)
	id := c.mustCreate(phoneOnly("+910000000003"))
	c.runWorker(local)

	if d := c.deliveryOf(id); d["status"] != "failed" || d["last_error"] != "http_410" {
		t.Fatalf("delivery = %v", d)
	}
	c.do(http.MethodGet, "/v1/webhook_endpoints/"+endpoint, nil).want(t, http.StatusOK,
		"status", "disabled", "disabled_reason", "endpoint_returned_410")

	// A disabled endpoint receives nothing more.
	c.mustCreate(phoneOnly("+910000000003"))
	c.runWorker(local)
	if n := len(rcv.got()); n != 1 {
		t.Fatalf("a disabled endpoint got %d requests", n)
	}
}

func TestADeletedEndpointReceivesNothing(t *testing.T) {
	c := newClient(t)
	rcv := newReceiver(t)
	endpoint, _ := c.mustAddEndpoint(rcv.URL)
	c.mustCreate(phoneOnly("+910000000003"))
	c.do(http.MethodDelete, "/v1/webhook_endpoints/"+endpoint, nil).want(t, http.StatusOK)
	c.runWorker(local)
	if n := len(rcv.got()); n != 0 {
		t.Fatalf("a deleted endpoint got %d requests", n)
	}
}

// In production the worker must not reach private addresses, even for an
// endpoint that was somehow saved with one.
func TestTheWorkerRefusesPrivateAddresses(t *testing.T) {
	c := newClient(t)
	rcv := newReceiver(t) // listens on loopback
	c.mustAddEndpoint(rcv.URL)
	id := c.mustCreate(phoneOnly("+910000000003"))

	c.runWorker(webhook.Options{AllowPrivateTargets: false, Secrets: testKeys})
	if n := len(rcv.got()); n != 0 {
		t.Fatalf("the worker reached a private address %d times", n)
	}
	if d := c.deliveryOf(id); d["status"] != "pending" || d["last_error"] != "blocked_address" || d["last_response_status"] != nil {
		t.Fatalf("delivery = %v", d)
	}
}
