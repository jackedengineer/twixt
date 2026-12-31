package api_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"sync"
	"testing"

	"github.com/jackedengineer/twixt/internal/apikey"
	"github.com/jackedengineer/twixt/internal/auth"
	"github.com/jackedengineer/twixt/internal/billing"
	"github.com/jackedengineer/twixt/internal/email"
	"github.com/jackedengineer/twixt/internal/fault"
	"github.com/jackedengineer/twixt/internal/id"
	"github.com/jackedengineer/twixt/internal/ledger"
)

// liveClient is a project with a live key and rupees in its wallet.
func liveClient(t *testing.T, rupees int64) *client {
	t.Helper()
	c := newClient(t).another(apikey.Live)
	if rupees > 0 {
		c.topUp(rupees * ledger.MicrosPerRupee)
	}
	c.ownDomain("acme.example")
	return c
}

// ownDomain gives the project a verified live domain, taking it from any
// project an earlier test gave it to: a live domain has one owner.
func (c *client) ownDomain(name string) {
	c.t.Helper()
	c.exec("DELETE FROM domains WHERE name = $1 AND mode = 'live'", name)
	c.exec("INSERT INTO domains (id, project_id, mode, name, status, verified_at) VALUES ($1, $2, 'live', $3, 'verified', now())", id.New("dom"), c.proj.id, name)
}

func (c *client) exec(sql string, args ...any) {
	c.t.Helper()
	if _, err := c.pool.Exec(context.Background(), sql, args...); err != nil {
		c.t.Fatal(err)
	}
}

func (c *client) topUp(micros int64) {
	c.t.Helper()
	ctx := context.Background()
	tx, err := c.pool.Begin(ctx)
	if err != nil {
		c.t.Fatal(err)
	}
	if err := ledger.TopUp(ctx, tx, c.proj.id, micros, id.New("pay")); err != nil {
		c.t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		c.t.Fatal(err)
	}
}

// wantBalance checks the wallet as the API reports it.
func (c *client) wantBalance(available, reserved, spentToday string) {
	c.t.Helper()
	c.do(http.MethodGet, "/v1/balance", nil).want(c.t, http.StatusOK, "object", "balance",
		"available.amount", available, "reserved.amount", reserved, "spent_today.amount", spentToday, "available.currency", "INR")
}

func (c *client) stored() int {
	c.t.Helper()
	r := c.do(http.MethodGet, "/v1/emails", nil)
	r.want(c.t, http.StatusOK)
	return len(r.body["data"].([]any))
}

// provider is a mail provider that does as it is told. The delivery worker
// serves every project, so a provider may also be offered emails that
// earlier tests left queued; tests look only at their own.
type provider struct {
	mu    sync.Mutex
	err   error                    // what Send returns; nil accepts
	tried map[string]int           // how many times each email was offered
	sent  map[string]email.Message // the emails that were accepted
}

func (p *provider) Send(_ context.Context, m email.Message) (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.tried == nil {
		p.tried, p.sent = map[string]int{}, map[string]email.Message{}
	}
	p.tried[m.ID]++
	if p.err != nil {
		return "", p.err
	}
	p.sent[m.ID] = m
	return "prov-" + m.ID, nil
}

func (p *provider) fail(err error) {
	p.mu.Lock()
	p.err = err
	p.mu.Unlock()
}

// deliver runs the delivery worker once.
func (c *client) deliver(p email.Sender) {
	c.t.Helper()
	d := email.NewDeliverer(c.pool, p, slog.New(slog.NewTextHandler(io.Discard, nil)))
	// The worker takes a bounded batch, and other tests leave emails
	// queued, so run until nothing is due.
	for {
		n, err := d.RunOnce(context.Background())
		if err != nil {
			c.t.Fatal(err)
		}
		if n == 0 {
			return
		}
	}
}

// makeDue brings a retry forward, as time passing would.
func (c *client) makeDue(emailID string) {
	c.exec("UPDATE emails SET next_attempt_at = now() WHERE id = $1", emailID)
}

// Nobody reviews a project before it sends live: it starts live, on a
// small daily limit.
func TestANewProjectMaySendLiveWithinASmallDailyLimit(t *testing.T) {
	c := newClient(t).another(apikey.Live)
	c.do(http.MethodGet, "/v1/balance", nil).want(t, http.StatusOK, "live", true, "suspension", nil, "daily_spend_limit.amount", "5.00")
	c.topUp(ledger.MicrosPerRupee)
	c.ownDomain("acme.example")
	c.send(welcome(nil)).want(t, http.StatusCreated, "mode", "live")
}

func TestASuspendedProjectCannotSendUntilResumed(t *testing.T) {
	c := liveClient(t, 1)
	other := c.another(apikey.Live)
	ctx := context.Background()
	c.send(welcome(nil)).want(t, http.StatusCreated, "mode", "live")

	if did, err := billing.Suspend(ctx, c.pool, c.proj.id, billing.SuspendedManual); err != nil || !did {
		t.Fatalf("suspend: did = %v, err = %v", did, err)
	}
	before := c.stored()
	c.send(welcome(nil)).want(t, http.StatusForbidden, "error.type", "permission_error", "error.code", "project_suspended")
	c.create(emailTo(someone())).want(t, http.StatusForbidden, "error.code", "project_suspended")
	if c.stored() != before {
		t.Fatal("an email was stored for a suspended project")
	}
	c.do(http.MethodGet, "/v1/balance", nil).want(t, http.StatusOK, "live", false, "suspension.reason", "manual")
	c.wantAnnounced(c.proj.id, "project.suspended")
	c.events("?type=project.suspended").want(t, http.StatusOK, "data.0.data.live", false, "data.0.data.object", "balance")

	// Suspending again changes nothing, and the first reason stands.
	if did, err := billing.Suspend(ctx, c.pool, c.proj.id, billing.SuspendedBounces); err != nil || did {
		t.Fatalf("suspending twice: did = %v, err = %v", did, err)
	}
	if did, err := billing.Suspend(ctx, c.pool, "proj_does_not_exist", billing.SuspendedManual); err != nil || did {
		t.Fatalf("suspending an unknown project: did = %v, err = %v", did, err)
	}
	c.do(http.MethodGet, "/v1/balance", nil).want(t, http.StatusOK, "suspension.reason", "manual")

	// Another project is not touched, and hears nothing of it.
	other.do(http.MethodGet, "/v1/balance", nil).want(t, http.StatusOK, "live", true)
	if n := len(other.announced(c.proj.id)); n != 0 {
		t.Fatalf("another project sees %d of the events", n)
	}

	if did, err := billing.Resume(ctx, c.pool, c.proj.id); err != nil || !did {
		t.Fatalf("resume: did = %v, err = %v", did, err)
	}
	if did, err := billing.Resume(ctx, c.pool, c.proj.id); err != nil || did {
		t.Fatalf("resuming twice: did = %v, err = %v", did, err)
	}
	c.send(welcome(nil)).want(t, http.StatusCreated, "mode", "live")
	c.do(http.MethodGet, "/v1/balance", nil).want(t, http.StatusOK, "live", true, "suspension", nil)
	c.wantAnnounced(c.proj.id, "project.suspended", "project.resumed")
}

func TestALiveEmailNeedsMoneyInTheWallet(t *testing.T) {
	c := liveClient(t, 0)
	c.send(welcome(nil)).want(t, http.StatusPaymentRequired, "error.type", "payment_error", "error.code", "insufficient_balance")
	if c.stored() != 0 {
		t.Fatal("an email was stored that could not be paid for")
	}
	c.wantBalance("0.00", "0.00", "0.00")
}

func TestALiveEmailIsQueuedAndItsCostHeld(t *testing.T) {
	c := liveClient(t, 1)
	r := c.send(welcome(obj{"cc": "ravi@example.com"}))
	// Two recipients, 0.05 each.
	r.want(t, http.StatusCreated, "status", "queued", "mode", "live", "cost.amount", "0.10", "cost.currency", "INR")
	if got := eventTypes(r); got != "email.queued" {
		t.Fatalf("events = %s, want only email.queued: nothing has been sent yet", got)
	}
	c.wantBalance("0.90", "0.10", "0.10")
	c.do(http.MethodGet, "/v1/balance", nil).want(t, http.StatusOK, "live", true, "daily_spend_limit.amount", "5.00")
	if n := len(c.do(http.MethodGet, "/v1/events", nil).body["data"].([]any)); n != 0 {
		t.Fatalf("%d events announced before anything was sent", n)
	}
}

func TestTestModeNeverTouchesTheWallet(t *testing.T) {
	live := liveClient(t, 1)
	test := &client{t: t, srv: live.srv, pool: live.pool, proj: live.proj}
	key, err := apikey.Generate(apikey.Test)
	if err != nil {
		t.Fatal(err)
	}
	live.exec("INSERT INTO api_keys (id, project_id, name, mode, key_hash, last_four) VALUES ($1, $2, 'test', 'test', $3, $4)",
		id.New("key"), live.proj.id, key.Hash, key.LastFour)
	test.proj.key = key
	test.send(welcome(nil)).want(t, http.StatusCreated, "status", "delivered", "cost.amount", "0.00")
	test.wantBalance("1.00", "0.00", "0.00")
}

func TestARetriedLiveSendIsHeldOnce(t *testing.T) {
	c := liveClient(t, 1)
	key := id.New("idem")
	first := c.do(http.MethodPost, "/v1/emails", welcome(nil), "Idempotency-Key", key)
	first.want(t, http.StatusCreated)
	again := c.do(http.MethodPost, "/v1/emails", welcome(nil), "Idempotency-Key", key)
	again.want(t, http.StatusCreated, "id", first.body["id"])
	c.wantBalance("0.95", "0.05", "0.05")
	if c.stored() != 1 {
		t.Fatal("the retry stored a second email")
	}
}

// The error says to add money and send the same request again. A job that
// retries with its original key must then succeed, not be handed the
// refusal it got while the wallet was empty.
func TestARefusalForAnEmptyWalletDoesNotUseUpTheKey(t *testing.T) {
	c := liveClient(t, 0)
	key := id.New("idem")
	c.do(http.MethodPost, "/v1/emails", welcome(nil), "Idempotency-Key", key).
		want(t, http.StatusPaymentRequired, "error.code", "insufficient_balance")
	if c.stored() != 0 {
		t.Fatal("a refused send stored an email")
	}

	c.topUp(ledger.MicrosPerRupee)
	sent := c.do(http.MethodPost, "/v1/emails", welcome(nil), "Idempotency-Key", key)
	sent.want(t, http.StatusCreated, "status", "queued")
	if sent.header.Get("Idempotent-Replayed") != "" {
		t.Fatal("the refusal was replayed")
	}

	// From here the key is used up: a further retry sends nothing more.
	again := c.do(http.MethodPost, "/v1/emails", welcome(nil), "Idempotency-Key", key)
	again.want(t, http.StatusCreated, "id", sent.body["id"])
	if again.header.Get("Idempotent-Replayed") != "true" || c.stored() != 1 {
		t.Fatalf("retry after success: replayed=%q, stored=%d", again.header.Get("Idempotent-Replayed"), c.stored())
	}
	c.wantBalance("0.95", "0.05", "0.05")
}

func TestTheDailySpendLimitRefusesWhatWouldExceedIt(t *testing.T) {
	c := liveClient(t, 1)
	c.exec("UPDATE projects SET daily_spend_cap_micros = 120000 WHERE id = $1", c.proj.id) // 0.12 rupees
	c.send(welcome(nil)).want(t, http.StatusCreated)
	c.send(welcome(nil)).want(t, http.StatusCreated)
	c.send(welcome(nil)).want(t, http.StatusTooManyRequests, "error.type", "rate_limit_error", "error.code", "daily_spend_limit_reached")
	c.wantBalance("0.90", "0.10", "0.10")
	if c.stored() != 2 {
		t.Fatal("the refused email was stored")
	}
	// Yesterday's spend does not count against today.
	c.exec("UPDATE live_spend_days SET day = day - 2 WHERE project_id = $1", c.proj.id)
	c.send(welcome(nil)).want(t, http.StatusCreated)
}

func TestAnEmailThatIsNeverSentGivesBackItsShareOfTheDailyLimit(t *testing.T) {
	c := liveClient(t, 1)
	c.exec("UPDATE projects SET daily_spend_cap_micros = 50000 WHERE id = $1", c.proj.id) // 0.05 rupees: one email
	c.mustSend(welcome(nil))
	c.send(welcome(nil)).want(t, http.StatusTooManyRequests, "error.code", "daily_spend_limit_reached")
	c.deliver(refusing())
	c.wantBalance("1.00", "0.00", "0.00")
	c.send(welcome(nil)).want(t, http.StatusCreated)
}

// The API holds money for new emails while the worker gives it back for
// ones it gave up on. Both touch the wallet and the day's spend, and must
// not end up waiting on each other.
func TestEmailsAreAcceptedWhileOthersAreGivenUp(t *testing.T) {
	c := liveClient(t, 5)
	for range 12 {
		c.mustSend(welcome(nil))
	}
	var wg sync.WaitGroup
	statuses := make(chan int, 12)
	for range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			statuses <- c.send(welcome(nil)).status
		}()
	}
	c.deliver(refusing())
	wg.Wait()
	close(statuses)
	for s := range statuses {
		if s != http.StatusCreated {
			t.Fatalf("an email was answered %d while others were being given up", s)
		}
	}
	c.deliver(refusing())
	c.wantBalance("5.00", "0.00", "0.00")
}

// refusing is a provider that turns every email down for good.
func refusing() *provider {
	return &provider{err: &email.RejectedError{Reason: email.ReasonSenderNotVerified}}
}

// Many requests at once must not spend money the wallet does not have.
func TestConcurrentLiveSendsCannotOverdrawTheWallet(t *testing.T) {
	c := liveClient(t, 0)
	c.topUp(100_000) // enough for exactly two
	var wg sync.WaitGroup
	statuses := make(chan int, 12)
	for range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			statuses <- c.send(welcome(nil)).status
		}()
	}
	wg.Wait()
	close(statuses)
	count := map[int]int{}
	for s := range statuses {
		count[s]++
	}
	if count[http.StatusCreated] != 2 || count[http.StatusPaymentRequired] != 10 {
		t.Fatalf("statuses = %v, want 2 accepted and 10 refused", count)
	}
	c.wantBalance("0.00", "0.10", "0.10")
}

func TestOneProjectsWalletIsInvisibleToAnother(t *testing.T) {
	rich := liveClient(t, 5)
	rich.mustSend(welcome(nil))
	poor := rich.another(apikey.Live)
	poor.wantBalance("0.00", "0.00", "0.00")
	poor.send(welcome(nil)).want(t, http.StatusPaymentRequired, "error.code", "insufficient_balance")
	rich.wantBalance("4.95", "0.05", "0.05")
}

func TestAnAcceptedEmailIsSentAnnouncedAndCharged(t *testing.T) {
	c := liveClient(t, 1)
	emailID := c.mustSend(welcome(obj{"reply_to": "help@acme.example", "headers": obj{"X-Entity-Ref-ID": "order-42"}, "text": "Hello"}))
	p := &provider{}
	c.deliver(p)
	if m := p.sent[emailID]; m.From != `"Acme" <login@acme.example>` || len(m.To) != 1 || m.To[0] != "asha@example.com" ||
		m.Subject != "Welcome" || m.HTML != "<p>Hello</p>" || m.Text != "Hello" || m.Headers["X-Entity-Ref-ID"] != "order-42" ||
		len(m.ReplyTo) != 1 || m.ID != emailID {
		t.Fatalf("provider was handed %+v", m)
	}

	r := c.do(http.MethodGet, "/v1/emails/"+emailID, nil)
	r.want(t, http.StatusOK, "status", "sent", "cost.amount", "0.05")
	if got := eventTypes(r); got != "email.queued email.sent" {
		t.Fatalf("events = %s", got)
	}
	// Charged: the hold became revenue.
	c.wantBalance("0.95", "0.00", "0.05")

	events := c.do(http.MethodGet, "/v1/events", nil)
	events.want(t, http.StatusOK, "data.0.type", "email.sent", "data.0.data.id", emailID, "data.0.data.status", "sent", "data.0.mode", "live")

	// Nothing is left to do, and nothing is sent or charged twice.
	c.deliver(p)
	if p.tried[emailID] != 1 {
		t.Fatalf("offered to the provider %d times, want 1", p.tried[emailID])
	}
}

func TestARejectedEmailFailsWithAReasonAndCostsNothing(t *testing.T) {
	c := liveClient(t, 1)
	emailID := c.mustSend(welcome(nil))
	p := &provider{err: &email.RejectedError{Reason: email.ReasonSenderNotVerified}}
	c.deliver(p)

	r := c.do(http.MethodGet, "/v1/emails/"+emailID, nil)
	r.want(t, http.StatusOK, "status", "failed", "events.1.type", "email.failed", "events.1.failure.reason", "sender_not_verified")
	if s, _ := at(r.body, "events", 1, "failure", "suggestion").(string); s == "" {
		t.Fatal("the failure has no suggestion")
	}
	// The hold came back, and a failed email does not count as spend.
	c.wantBalance("1.00", "0.00", "0.00")
	c.do(http.MethodGet, "/v1/events", nil).want(t, http.StatusOK, "data.0.type", "email.failed", "data.0.data.status", "failed")
	c.deliver(p)
	if p.tried[emailID] != 1 {
		t.Fatal("a failed email was attempted again")
	}
}

func TestATemporaryFailureIsRetriedAndChargedOnlyOnSuccess(t *testing.T) {
	c := liveClient(t, 1)
	emailID := c.mustSend(welcome(nil))
	p := &provider{err: errors.New("provider: throttled")}
	c.deliver(p)

	c.do(http.MethodGet, "/v1/emails/"+emailID, nil).want(t, http.StatusOK, "status", "queued")
	c.wantBalance("0.95", "0.05", "0.05") // still held, not charged
	c.deliver(p)
	if p.tried[emailID] != 1 {
		t.Fatal("the retry ran before it was due")
	}

	p.fail(nil)
	c.makeDue(emailID)
	c.deliver(p)
	c.do(http.MethodGet, "/v1/emails/"+emailID, nil).want(t, http.StatusOK, "status", "sent")
	c.wantBalance("0.95", "0.00", "0.05")
}

func TestAnEmailThatNeverGetsThroughFailsAndIsRefunded(t *testing.T) {
	c := liveClient(t, 1)
	emailID := c.mustSend(welcome(nil))
	p := &provider{err: errors.New("provider: down")}
	for range email.MaxSendAttempts {
		c.makeDue(emailID)
		c.deliver(p)
	}
	c.do(http.MethodGet, "/v1/emails/"+emailID, nil).want(t, http.StatusOK,
		"status", "failed", "events.1.failure.reason", "provider_unavailable")
	c.wantBalance("1.00", "0.00", "0.00")
	c.deliver(p)
	if p.tried[emailID] != email.MaxSendAttempts {
		t.Fatalf("offered %d times, want %d", p.tried[emailID], email.MaxSendAttempts)
	}
}

func TestWorkersShareTheQueueWithoutSendingTwice(t *testing.T) {
	c := liveClient(t, 5)
	ids := map[string]bool{}
	for range 20 {
		ids[c.mustSend(welcome(nil))] = true
	}
	p := &provider{}
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c.deliver(p)
		}()
	}
	wg.Wait()
	for emailID := range ids {
		if p.tried[emailID] != 1 {
			t.Fatalf("%s was offered %d times", emailID, p.tried[emailID])
		}
	}
	c.wantBalance("4.00", "0.00", "1.00")
}

// A worker that dies mid-send must not strand the email or its hold.
func TestAnEmailClaimedByADeadWorkerIsPickedUpAgain(t *testing.T) {
	c := liveClient(t, 1)
	emailID := c.mustSend(welcome(nil))
	c.exec("UPDATE emails SET leased_until = now() + interval '1 minute', send_attempts = 1 WHERE id = $1", emailID)
	p := &provider{}
	c.deliver(p)
	if p.tried[emailID] != 0 {
		t.Fatal("an email another worker holds was taken")
	}
	c.exec("UPDATE emails SET leased_until = now() - interval '1 second' WHERE id = $1", emailID)
	c.deliver(p)
	if p.tried[emailID] != 1 {
		t.Fatalf("offered %d times after the lease lapsed, want 1", p.tried[emailID])
	}
	c.do(http.MethodGet, "/v1/emails/"+emailID, nil).want(t, http.StatusOK, "status", "sent")
	c.wantBalance("0.95", "0.00", "0.05")
}

func TestLiveEmailIsRefusedWhenNoProviderIsConfigured(t *testing.T) {
	c := liveClient(t, 1)
	svc := email.New(c.pool, email.Options{})
	_, err := svc.Send(context.Background(), auth.Principal{ProjectID: c.proj.id, Mode: apikey.Live},
		email.SendParams{From: "a@acme.example", To: []string{"asha@example.com"}, Subject: "Hi", Text: "x"})
	if !errors.Is(err, fault.ErrLiveUnavailable) {
		t.Fatalf("err = %v, want live unavailable", err)
	}
	c.wantBalance("1.00", "0.00", "0.00")
}
