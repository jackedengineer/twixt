package api_test

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"testing"

	"github.com/jackedengineer/twixt/internal/apikey"
	"github.com/jackedengineer/twixt/internal/email"
	"github.com/jackedengineer/twixt/internal/ledger"
)

// sentCode starts a live verification of addr, has the provider accept the
// email, and returns the ids of the verification and its attempt, and the
// code the person received.
func (c *client) sentCode(addr string) (verID, attID, code string) {
	c.t.Helper()
	r := c.create(emailTo(addr))
	r.want(c.t, http.StatusCreated, "status", "pending")
	verID, attID = r.body["id"].(string), attemptID(r, 0)
	p := &provider{}
	c.sendCodes(p)
	c.get(verID).want(c.t, http.StatusOK, "attempts.0.status", "sent")
	return verID, attID, codeIn(c.t, p.sent[attID])
}

// announced lists the types of the events about an object, oldest first.
func (c *client) announced(objectID string) []string {
	c.t.Helper()
	r := c.do(http.MethodGet, "/v1/events?object_id="+objectID, nil)
	r.want(c.t, http.StatusOK)
	var types []string
	for _, e := range r.body["data"].([]any) {
		types = append(types, at(e, "type").(string))
	}
	slices.Reverse(types)
	return types
}

func (c *client) wantAnnounced(objectID string, types ...string) {
	c.t.Helper()
	if got := c.announced(objectID); !slices.Equal(got, types) {
		c.t.Fatalf("events = %v, want %v", got, types)
	}
}

func (c *client) wantSuppressed(addr string, want bool) {
	c.t.Helper()
	if got := len(c.suppressions("?email=" + addr).body["data"].([]any)); (got == 1) != want {
		c.t.Fatalf("%d suppressions for the address, want suppressed = %v", got, want)
	}
}

func bounced(attID, addr string, permanent bool) email.Report {
	reason := email.BounceTemporary
	if permanent {
		reason = email.BounceMailboxNotFound
	}
	return email.Report{EmailID: attID, Type: email.EventBounced, Permanent: permanent, BounceReason: reason, Recipients: to(addr)}
}

func TestADeliveryReportMarksTheCodeDelivered(t *testing.T) {
	c := liveClient(t, 1)
	addr := someone()
	verID, attID, code := c.sentCode(addr)
	for range 2 {
		c.mustReport(email.Report{EmailID: attID, Type: email.EventDelivered, Recipients: to(addr)})
	}
	got := c.get(verID)
	got.want(t, http.StatusOK, "status", "pending", "attempts.0.status", "delivered", "attempts.0.reason", nil)
	if at(got.body, "attempts", 0, "delivered_at") == nil {
		t.Error("delivered_at is not set")
	}
	c.wantSuppressed(addr, false)
	c.wantAnnounced(verID, "verification.created")
	c.check(verID, code).want(t, http.StatusOK, "valid", true)
}

func TestAPermanentBounceOfACodeFailsTheVerificationAndSuppresses(t *testing.T) {
	c := liveClient(t, 1)
	addr := someone()
	verID, attID, code := c.sentCode(addr)
	report := bounced(attID, "forwarded-"+addr, true) // a bounce can name another mailbox
	c.mustReport(report)

	failed := c.get(verID)
	failed.want(t, http.StatusOK, "status", "failed", "reason", "undeliverable",
		"attempts.0.status", "undelivered", "attempts.0.reason", "bounced", "attempts.0.delivered_at", nil, "attempts.0.cost.amount", "0.04")
	c.wantAnnounced(verID, "verification.created", "verification.bounced", "verification.failed")
	c.do(http.MethodGet, "/v1/events?object_id="+verID, nil).want(t, http.StatusOK,
		"data.0.data.status", "failed", "data.1.data.status", "pending", "data.1.data.attempts.0.reason", "bounced")
	c.check(verID, code).want(t, http.StatusOK, "valid", false, "reason", "failed")
	c.wantBalance("0.96", "0.00", "0.04") // it was sent, so it is charged

	s := c.suppressions("?email=" + addr)
	s.want(t, http.StatusOK, "data.0.reason", "hard_bounce", "data.0.verification_id", verID, "data.0.email_id", nil, "data.0.mode", "live")
	c.wantSuppressed("forwarded-"+addr, false)

	// A repeat changes nothing, even after the customer lifts the suppression.
	c.mustReport(report)
	c.do(http.MethodDelete, "/v1/suppressions/"+at(s.body, "data", 0, "id").(string), nil).want(t, http.StatusOK)
	c.mustReport(report)
	c.wantSuppressed(addr, false)
	c.wantAnnounced(verID, "verification.created", "verification.bounced", "verification.failed")
	if again := c.get(verID); again.raw != failed.raw {
		t.Fatalf("a repeated report changed the verification:\n%s\n%s", failed.raw, again.raw)
	}
}

func TestATemporaryBounceLeavesTheCodeWorking(t *testing.T) {
	c := liveClient(t, 1)
	addr := someone()
	verID, attID, code := c.sentCode(addr)
	for range 2 {
		c.mustReport(bounced(attID, addr, false))
	}
	c.get(verID).want(t, http.StatusOK, "status", "pending", "attempts.0.status", "undelivered", "attempts.0.reason", "bounced_temporarily")
	c.wantSuppressed(addr, false)
	c.wantAnnounced(verID, "verification.created", "verification.bounced")
	// An out-of-office reply is reported this way, and that person has it.
	c.check(verID, code).want(t, http.StatusOK, "valid", true, "verification.verified_to.email", addr)
}

func TestAComplaintAboutACodeSuppressesAndTheCodeStillWorks(t *testing.T) {
	c := liveClient(t, 1)
	addr := someone()
	verID, attID, code := c.sentCode(addr)
	complaint := email.Report{EmailID: attID, Type: email.EventComplained, Recipients: to(addr)}
	c.mustReport(complaint)
	c.mustReport(complaint)
	got := c.get(verID)
	got.want(t, http.StatusOK, "status", "pending", "attempts.0.status", "delivered", "attempts.0.reason", "complained")
	if at(got.body, "attempts", 0, "delivered_at") == nil {
		t.Error("a complaint means it arrived, but delivered_at is not set")
	}
	c.suppressions("?email="+addr).want(t, http.StatusOK, "data.0.reason", "complaint", "data.0.verification_id", verID)
	c.wantAnnounced(verID, "verification.created", "verification.complained")
	c.check(verID, code).want(t, http.StatusOK, "valid", true)
}

// Reports arrive in any order; the attempt ends the same way regardless.
func TestReportsAboutACodeSettleTheSameInAnyOrder(t *testing.T) {
	c := liveClient(t, 1)
	delivered := func(id, addr string) email.Report {
		return email.Report{EmailID: id, Type: email.EventDelivered, Recipients: to(addr)}
	}
	soft := func(id, addr string) email.Report { return bounced(id, addr, false) }
	hard := func(id, addr string) email.Report { return bounced(id, addr, true) }
	for _, tc := range []struct {
		name           string
		reports        []func(id, addr string) email.Report
		status, reason any
	}{
		{"delivered, then an auto-reply", []func(string, string) email.Report{delivered, soft}, "delivered", nil},
		{"an auto-reply, then delivered", []func(string, string) email.Report{soft, delivered}, "delivered", nil},
		{"accepted, then bounced for good", []func(string, string) email.Report{delivered, hard}, "undelivered", "bounced"},
		{"bounced for good, then accepted", []func(string, string) email.Report{hard, delivered}, "undelivered", "bounced"},
	} {
		addr := someone()
		verID, attID, _ := c.sentCode(addr)
		for _, r := range tc.reports {
			c.mustReport(r(attID, addr))
		}
		got := c.get(verID)
		if s, r := at(got.body, "attempts", 0, "status"), at(got.body, "attempts", 0, "reason"); s != tc.status || r != tc.reason {
			t.Errorf("%s: attempt is %v (%v), want %v (%v)", tc.name, s, r, tc.status, tc.reason)
		}
	}
}

func TestABounceAfterTheVerificationEndedStillSuppresses(t *testing.T) {
	c := liveClient(t, 1)
	addr := someone()
	verID, attID, _ := c.sentCode(addr)
	c.do(http.MethodPost, "/v1/verifications/"+verID+"/cancel", nil).want(t, http.StatusOK)
	c.mustReport(bounced(attID, addr, true))
	c.get(verID).want(t, http.StatusOK, "status", "canceled", "reason", "canceled_by_customer", "attempts.0.reason", "bounced")
	c.wantSuppressed(addr, true)
	c.wantAnnounced(verID, "verification.created", "verification.canceled", "verification.bounced")
}

func TestReportsAboutCodesThatWereNotSentAreHeldBackOrIgnored(t *testing.T) {
	c := liveClient(t, 1)
	addr := someone()
	r := c.create(emailTo(addr))
	verID, attID := r.body["id"].(string), attemptID(r, 0)
	// It overtook our record of the send: it must come back, not be lost.
	if err := c.report(bounced(attID, addr, true)); !errors.Is(err, email.ErrNotReady) {
		t.Fatalf("report on a queued code: err = %v, want ErrNotReady", err)
	}
	c.get(verID).want(t, http.StatusOK, "status", "pending", "attempts.0.status", "queued")
	c.wantSuppressed(addr, false)
	c.sendCodes(&provider{})
	c.mustReport(bounced(attID, addr, true))
	c.get(verID).want(t, http.StatusOK, "status", "failed", "attempts.0.reason", "bounced")
	c.wantSuppressed(addr, true)

	// Refused by the provider, simulated, or unknown: nothing to apply.
	other := someone()
	refused := c.create(emailTo(other))
	c.sendCodes(&provider{err: &email.RejectedError{Reason: email.ReasonRejected}})
	test := c.another(apikey.Test)
	simulated := test.create(emailTo(other))
	for _, id := range []string{attemptID(refused, 0), attemptID(simulated, 0), "att_doesnotexist"} {
		c.mustReport(bounced(id, other, true))
	}
	c.get(refused.body["id"].(string)).want(t, http.StatusOK, "attempts.0.reason", "rejected_by_provider")
	test.get(simulated.body["id"].(string)).want(t, http.StatusOK, "status", "pending", "attempts.0.status", "delivered")
	c.wantSuppressed(other, false)
	test.wantSuppressed(other, false)
}

// Two workers can be handed the same report at once.
func TestConcurrentReportsAboutACodeAreAppliedOnce(t *testing.T) {
	c := liveClient(t, 1)
	addr := someone()
	verID, attID, _ := c.sentCode(addr)
	errs := make(chan error, 8)
	for range cap(errs) {
		go func() { errs <- c.report(bounced(attID, addr, true)) }()
	}
	for range cap(errs) {
		if err := <-errs; err != nil {
			t.Error(err)
		}
	}
	c.wantAnnounced(verID, "verification.created", "verification.bounced", "verification.failed")
	var n int
	if err := c.pool.QueryRow(context.Background(), "SELECT count(*) FROM suppressions WHERE address = $1", addr).Scan(&n); err != nil || n != 1 {
		t.Fatalf("%d suppressions, err = %v, want 1", n, err)
	}
}

func TestASuppressedAddressIsNotSentACodeOrCharged(t *testing.T) {
	c := liveClient(t, 1)
	addr := someone()
	c.do(http.MethodPost, "/v1/suppressions", obj{"email": addr}).want(t, http.StatusCreated)

	r := c.create(emailTo(addr))
	r.want(t, http.StatusCreated, "status", "failed", "reason", "undeliverable", "resend_available_at", nil,
		"attempts.0.channel", "email", "attempts.0.status", "skipped", "attempts.0.reason", "recipient_suppressed",
		"attempts.0.cost.amount", "0.00", "attempts.0.sent_at", nil, "cost.amount", "0.00")
	verID := r.body["id"].(string)
	c.wantAnnounced(verID, "verification.created", "verification.failed")
	p := &provider{}
	c.sendCodes(p)
	if p.tried[attemptID(r, 0)] != 0 {
		t.Fatal("a code was sent to a suppressed address")
	}
	c.wantBalance("1.00", "0.00", "0.00")

	// With a phone number too, the reason for each channel is its own.
	c.create(obj{"to": obj{"phone_number": "+919811122255", "email": addr}}).want(t, http.StatusCreated, "status", "failed",
		"attempts.0.reason", "channel_unavailable", "attempts.1.reason", "recipient_suppressed")

	// Lifting the suppression is all it takes.
	sup := at(c.suppressions("?email="+addr).body, "data", 0, "id").(string)
	c.do(http.MethodDelete, "/v1/suppressions/"+sup, nil).want(t, http.StatusOK)
	c.sentCode(addr)
}

func TestAResendToASuppressedAddressSendsNothing(t *testing.T) {
	c := liveClient(t, 1)
	addr := someone()
	verID, attID, code := c.sentCode(addr)
	c.mustReport(email.Report{EmailID: attID, Type: email.EventComplained, Recipients: to(addr)})
	c.cooldownOver(verID)

	re := c.do(http.MethodPost, "/v1/verifications/"+verID+"/resend", obj{})
	re.want(t, http.StatusOK, "status", "pending", "attempts.1.status", "skipped", "attempts.1.reason", "recipient_suppressed", "attempts.1.cost.amount", "0.00")
	c.create(emailTo(addr)).want(t, http.StatusOK, "id", verID, "status", "pending", "attempts.2.reason", "recipient_suppressed")
	c.wantBalance("0.96", "0.00", "0.04") // the first code only
	// The one that did arrive still counts.
	c.check(verID, code).want(t, http.StatusOK, "valid", true)
}

func TestACodeStillWaitingWhenItsAddressIsSuppressedIsNotSent(t *testing.T) {
	c := liveClient(t, 1)
	addr := someone()
	verID, attID, _ := c.sentCode(addr)
	c.cooldownOver(verID)
	re := c.do(http.MethodPost, "/v1/verifications/"+verID+"/resend", obj{})
	re.want(t, http.StatusOK, "attempts.1.status", "queued")
	c.wantBalance("0.92", "0.04", "0.08")

	// The first code bounces while the second waits, so one could still arrive.
	c.mustReport(bounced(attID, addr, true))
	c.get(verID).want(t, http.StatusOK, "status", "pending")

	p := &provider{}
	c.sendCodes(p)
	if p.tried[attemptID(re, 1)] != 0 {
		t.Fatal("the waiting code was sent to a suppressed address")
	}
	c.get(verID).want(t, http.StatusOK, "status", "failed", "reason", "undeliverable",
		"attempts.1.status", "skipped", "attempts.1.reason", "recipient_suppressed", "attempts.1.cost.amount", "0.00")
	c.wantBalance("0.96", "0.00", "0.04")
	c.wantAnnounced(verID, "verification.created", "verification.bounced", "verification.failed")
}

func TestOneProjectsSuppressionDoesNotStopAnothersCodes(t *testing.T) {
	a := liveClient(t, 1)
	b := a.another(apikey.Live)
	b.exec("UPDATE projects SET live_enabled_at = now() WHERE id = $1", b.proj.id)
	b.topUp(ledger.MicrosPerRupee)
	addr := someone()
	verA, attA, _ := a.sentCode(addr)
	verB, _, codeB := b.sentCode(addr)
	a.mustReport(bounced(attA, addr, true))

	a.wantSuppressed(addr, true)
	b.wantSuppressed(addr, false)
	b.get(verA).want(t, http.StatusNotFound)
	if n := len(b.announced(verA)); n != 0 {
		t.Fatalf("another project sees %d of the events", n)
	}
	b.get(verB).want(t, http.StatusOK, "status", "pending", "attempts.0.status", "sent")
	b.check(verB, codeB).want(t, http.StatusOK, "valid", true)
	b.sentCode(addr) // and can be sent another
}

// Test mode simulates every send, so its own suppressions change nothing.
func TestTestVerificationsIgnoreSuppressions(t *testing.T) {
	c := newClient(t)
	addr := someone()
	c.do(http.MethodPost, "/v1/suppressions", obj{"email": addr}).want(t, http.StatusCreated)
	r := c.create(emailTo(addr))
	r.want(t, http.StatusCreated, "status", "pending", "attempts.0.status", "delivered")
	c.check(r.body["id"].(string), emailCode).want(t, http.StatusOK, "valid", true)
}
