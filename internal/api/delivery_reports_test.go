package api_test

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/jackedengineer/twixt/internal/apikey"
	"github.com/jackedengineer/twixt/internal/email"
	"github.com/jackedengineer/twixt/internal/id"
	"github.com/jackedengineer/twixt/internal/store"
	"github.com/jackedengineer/twixt/internal/verify"
)

// report applies a provider's report the way the worker does: each service
// takes the reports about its own messages.
func (c *client) report(r email.Report) error {
	return errors.Join(
		email.New(c.pool, email.Options{}).Record(context.Background(), r),
		verify.New(c.pool, verifyOptions).Record(context.Background(), r),
	)
}

func (c *client) mustReport(r email.Report) {
	c.t.Helper()
	if err := c.report(r); err != nil {
		c.t.Fatal(err)
	}
}

// sentEmail sends a live email to the given recipients, has the provider
// accept it, and returns its id.
func (c *client) sentEmail(to ...string) string {
	c.t.Helper()
	r := c.send(welcome(obj{"to": to}))
	r.want(c.t, http.StatusCreated)
	c.deliver(&provider{})
	emailID := r.body["id"].(string)
	c.do(http.MethodGet, "/v1/emails/"+emailID, nil).want(c.t, http.StatusOK, "status", "sent")
	return emailID
}

func (c *client) suppressions(query string) reply {
	return c.do(http.MethodGet, "/v1/suppressions"+query, nil)
}

func to(addrs ...string) []email.Outcome {
	out := make([]email.Outcome, len(addrs))
	for i, a := range addrs {
		out[i] = email.Outcome{Address: a}
	}
	return out
}

func TestADeliveryReportMarksTheEmailDelivered(t *testing.T) {
	c := liveClient(t, 1)
	addr := someone()
	emailID := c.sentEmail(addr)
	delivered := email.Report{EmailID: emailID, Type: email.EventDelivered, Recipients: to(addr)}
	c.mustReport(delivered)

	c.do(http.MethodGet, "/v1/emails/"+emailID, nil).want(t, http.StatusOK,
		"status", "delivered", "events.2.type", "email.delivered", "events.2.recipient", addr)
	c.do(http.MethodGet, "/v1/events?object_id="+emailID, nil).want(t, http.StatusOK,
		"data.0.type", "email.delivered", "data.0.data.status", "delivered")

	// Providers repeat themselves. A repeat adds nothing and announces nothing.
	c.mustReport(delivered)
	if n := len(c.do(http.MethodGet, "/v1/emails/"+emailID, nil).body["events"].([]any)); n != 3 {
		t.Fatalf("%d timeline events after a repeated report, want 3", n)
	}
	if n := len(c.do(http.MethodGet, "/v1/events?object_id="+emailID, nil).body["data"].([]any)); n != 2 {
		t.Fatalf("%d events after a repeated report, want 2 (sent, delivered)", n)
	}
	if n := len(c.suppressions("").body["data"].([]any)); n != 0 {
		t.Fatal("a delivery suppressed an address")
	}
	c.wantBalance("0.95", "0.00", "0.05")
}

func TestAPermanentBounceSuppressesTheAddress(t *testing.T) {
	c := liveClient(t, 1)
	addr := someone()
	emailID := c.sentEmail(addr)
	c.mustReport(email.Report{
		EmailID: emailID, Type: email.EventBounced, Permanent: true, BounceReason: email.BounceMailboxNotFound,
		Recipients: []email.Outcome{{Address: addr, SMTPResponse: "550 5.1.1 user unknown"}},
	})

	got := c.do(http.MethodGet, "/v1/emails/"+emailID, nil)
	got.want(t, http.StatusOK, "status", "bounced", "events.2.type", "email.bounced", "events.2.recipient", addr,
		"events.2.bounce.type", "permanent", "events.2.bounce.reason", "mailbox_not_found", "events.2.bounce.smtp_response", "550 5.1.1 user unknown")
	if at(got.body, "events", 2, "bounce", "suggestion") == "" {
		t.Error("the bounce has no suggestion")
	}
	// A bounced email was still sent, so it is still charged.
	c.wantBalance("0.95", "0.00", "0.05")

	s := c.suppressions("?email=" + addr)
	s.want(t, http.StatusOK, "data.0.object", "suppression", "data.0.email", addr, "data.0.reason", "hard_bounce", "data.0.email_id", emailID, "data.0.mode", "live")

	// The address is now refused, before anything is stored or charged.
	before := c.stored()
	c.send(welcome(obj{"to": addr})).want(t, http.StatusBadRequest, "error.code", "recipient_suppressed", "error.param", "to[0]")
	c.send(welcome(obj{"to": someone(), "cc": []string{someone(), addr}})).want(t, http.StatusBadRequest, "error.code", "recipient_suppressed", "error.param", "cc[1]")
	if c.stored() != before {
		t.Fatal("a refused email was stored")
	}
	c.wantBalance("0.95", "0.00", "0.05")
	// Other addresses, and verification codes, are unaffected.
	c.send(welcome(obj{"to": someone()})).want(t, http.StatusCreated)
	c.create(emailTo(addr)).want(t, http.StatusCreated)

	c.do(http.MethodDelete, "/v1/suppressions/"+at(s.body, "data", 0, "id").(string), nil).want(t, http.StatusOK, "deleted", true)
	c.send(welcome(obj{"to": addr})).want(t, http.StatusCreated)
}

func TestATransientBounceDoesNotSuppress(t *testing.T) {
	c := liveClient(t, 1)
	addr := someone()
	emailID := c.sentEmail(addr)
	c.mustReport(email.Report{EmailID: emailID, Type: email.EventBounced, BounceReason: email.BounceMailboxFull, Recipients: to(addr)})
	c.do(http.MethodGet, "/v1/emails/"+emailID, nil).want(t, http.StatusOK,
		"status", "bounced", "events.2.bounce.type", "transient", "events.2.bounce.reason", "mailbox_full")
	if n := len(c.suppressions("").body["data"].([]any)); n != 0 {
		t.Fatal("a transient bounce suppressed the address")
	}
	c.send(welcome(obj{"to": addr})).want(t, http.StatusCreated)
}

func TestAComplaintSuppressesAndTheStatusNeverGoesBack(t *testing.T) {
	c := liveClient(t, 1)
	a, b := someone(), someone()
	emailID := c.sentEmail(a, b)
	c.mustReport(email.Report{EmailID: emailID, Type: email.EventDelivered, Recipients: to(a)})
	c.mustReport(email.Report{EmailID: emailID, Type: email.EventComplained, Recipients: to(a)})
	c.do(http.MethodGet, "/v1/emails/"+emailID, nil).want(t, http.StatusOK,
		"status", "complained", "events.3.type", "email.complained", "events.3.recipient", a, "events.3.complaint.type", "abuse")
	c.suppressions("?email="+a).want(t, http.StatusOK, "data.0.reason", "complaint")

	// The other recipient's delivery arrives late. It is recorded, but the
	// email stays at its most severe outcome.
	c.mustReport(email.Report{EmailID: emailID, Type: email.EventDelivered, Recipients: to(b)})
	c.do(http.MethodGet, "/v1/emails/"+emailID, nil).want(t, http.StatusOK, "status", "complained", "events.4.type", "email.delivered", "events.4.recipient", b)
	if n := len(c.suppressions("?email=" + b).body["data"].([]any)); n != 0 {
		t.Fatal("the recipient who did not complain was suppressed")
	}
}

func TestReportsThatDoNotApplyAreIgnoredOrHeldBack(t *testing.T) {
	c := liveClient(t, 1)
	addr := someone()
	// Not yet sent: the report must come back later, not be lost.
	queued := c.send(welcome(obj{"to": addr})).body["id"].(string)
	if err := c.report(email.Report{EmailID: queued, Type: email.EventDelivered, Recipients: to(addr)}); !errors.Is(err, email.ErrNotReady) {
		t.Fatalf("report on a queued email: err = %v, want ErrNotReady", err)
	}
	c.do(http.MethodGet, "/v1/emails/"+queued, nil).want(t, http.StatusOK, "status", "queued")
	c.deliver(&provider{})
	c.mustReport(email.Report{EmailID: queued, Type: email.EventDelivered, Recipients: to(addr)})
	c.do(http.MethodGet, "/v1/emails/"+queued, nil).want(t, http.StatusOK, "status", "delivered")

	// Never sent, a test email, an unknown email, another kind of id, an
	// unknown type: none can change anything.
	failed := c.send(welcome(obj{"to": someone()})).body["id"].(string)
	c.deliver(&provider{err: &email.RejectedError{Reason: email.ReasonRejected}})
	test := c.another(apikey.Test)
	testEmail := test.send(welcome(nil)).body["id"].(string)
	for _, r := range []email.Report{
		{EmailID: failed, Type: email.EventBounced, Permanent: true, Recipients: to(addr)},
		{EmailID: testEmail, Type: email.EventBounced, Permanent: true, Recipients: to("asha@example.com")},
		{EmailID: "em_doesnotexist", Type: email.EventDelivered, Recipients: to(addr)},
		{EmailID: "att_notanemail", Type: email.EventDelivered, Recipients: to(addr)},
		{EmailID: queued, Type: "email.opened", Recipients: to(addr)},
	} {
		c.mustReport(r)
	}
	c.do(http.MethodGet, "/v1/emails/"+failed, nil).want(t, http.StatusOK, "status", "failed")
	test.do(http.MethodGet, "/v1/emails/"+testEmail, nil).want(t, http.StatusOK, "status", "delivered")
	if n := len(c.suppressions("").body["data"].([]any)) + len(test.suppressions("").body["data"].([]any)); n != 0 {
		t.Fatalf("%d suppressions were created by reports that do not apply", n)
	}
}

func TestSuppressionsCanBeManagedByHand(t *testing.T) {
	c := newClient(t)
	c.do(http.MethodPost, "/v1/suppressions", obj{}).want(t, http.StatusBadRequest, "error.code", "parameter_missing", "error.param", "email")
	c.do(http.MethodPost, "/v1/suppressions", obj{"email": "not an address"}).want(t, http.StatusBadRequest, "error.code", "invalid_email")

	r := c.do(http.MethodPost, "/v1/suppressions", obj{"email": "Asha <Asha@Example.com>"})
	r.want(t, http.StatusCreated, "object", "suppression", "mode", "test", "email", "asha@example.com", "reason", "manual", "email_id", nil)
	supID := r.body["id"].(string)
	c.do(http.MethodPost, "/v1/suppressions", obj{"email": "asha@example.com"}).want(t, http.StatusOK, "id", supID)

	// Test mode refuses a suppressed recipient too, so it can be rehearsed.
	c.send(welcome(nil)).want(t, http.StatusBadRequest, "error.code", "recipient_suppressed", "error.param", "to[0]")

	for range 2 {
		c.do(http.MethodPost, "/v1/suppressions", obj{"email": someone()}).want(t, http.StatusCreated)
	}
	page := c.suppressions("?limit=2")
	page.want(t, http.StatusOK, "has_more", true)
	rest := c.suppressions("?limit=2&starting_after=" + at(page.body, "data", 1, "id").(string))
	rest.want(t, http.StatusOK, "has_more", false, "data.0.id", supID)
	c.suppressions("?starting_after=sup_nope").want(t, http.StatusBadRequest, "error.param", "starting_after")
	c.suppressions("?email=asha@example.com").want(t, http.StatusOK, "data.0.id", supID)
	if n := len(c.suppressions("?email=nobody@example.com").body["data"].([]any)); n != 0 {
		t.Fatalf("filter by an unsuppressed address returned %d", n)
	}

	// Another project, and this project's live mode, see none of it.
	for name, other := range map[string]*client{"another project": newClient(t), "live mode": liveClientOf(c)} {
		if n := len(other.suppressions("").body["data"].([]any)); n != 0 {
			t.Errorf("%s lists %d suppressions", name, n)
		}
		other.do(http.MethodDelete, "/v1/suppressions/"+supID, nil).want(t, http.StatusNotFound, "error.code", "suppression_not_found")
		other.suppressions("?starting_after="+supID).want(t, http.StatusBadRequest)
	}
	newClient(t).send(welcome(nil)).want(t, http.StatusCreated)

	c.do(http.MethodDelete, "/v1/suppressions/"+supID, nil).want(t, http.StatusOK, "id", supID, "deleted", true)
	c.do(http.MethodDelete, "/v1/suppressions/"+supID, nil).want(t, http.StatusNotFound)
	c.send(welcome(nil)).want(t, http.StatusCreated)
}

// liveClientOf returns a client for the same project with a live key.
func liveClientOf(c *client) *client {
	c.t.Helper()
	key, err := apikey.Generate(apikey.Live)
	if err != nil {
		c.t.Fatal(err)
	}
	row, err := store.New(c.pool).CreateAPIKey(context.Background(), store.CreateAPIKeyParams{
		ID: id.New("key"), ProjectID: c.proj.id, Name: "live", Mode: string(apikey.Live), KeyHash: key.Hash, LastFour: key.LastFour,
	})
	if err != nil {
		c.t.Fatal(err)
	}
	return &client{t: c.t, srv: c.srv, pool: c.pool, proj: project{id: c.proj.id, orgID: c.proj.orgID, key: key, keyID: row.ID}}
}
