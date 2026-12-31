package api_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/jackedengineer/twixt/internal/apikey"
	"github.com/jackedengineer/twixt/internal/email"
	"github.com/jackedengineer/twixt/internal/id"
	"github.com/jackedengineer/twixt/internal/ledger"
	"github.com/jackedengineer/twixt/internal/verify"
)

const codesFrom = "Twixt <verify@twixt.test>"

// sendCodes runs the worker that emails verification codes, once.
func (c *client) sendCodes(p email.Sender) {
	c.t.Helper()
	d := verify.NewDeliverer(c.pool, p, verifyOptions, codesFrom, slog.New(slog.NewTextHandler(io.Discard, nil)))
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

func emailTo(addr string) obj { return obj{"to": obj{"email": addr}} }

func someone() string { return id.New("user") + "@example.com" }

// attemptID returns the id of a verification's nth attempt.
func attemptID(r reply, n int) string { return at(r.body, "attempts", n, "id").(string) }

// codeIn reads the code out of the email the provider was handed, as the
// recipient would.
func codeIn(t *testing.T, m email.Message) string {
	t.Helper()
	code, _, ok := strings.Cut(m.Subject, " ")
	if !ok || !strings.Contains(m.Text, code) || !strings.Contains(m.HTML, code) {
		t.Fatalf("code email = %+v", m)
	}
	return code
}

func TestALiveVerificationNeedsMoney(t *testing.T) {
	c := newClient(t).another(apikey.Live)
	c.create(emailTo(someone())).want(t, http.StatusPaymentRequired, "error.code", "insufficient_balance")
	if n := len(c.do(http.MethodGet, "/v1/verifications", nil).body["data"].([]any)); n != 0 {
		t.Fatalf("%d verifications were stored from refused requests", n)
	}
}

// codesAtOnce asks for a live code for each of several people at the same
// moment and counts the answers by status.
func (c *client) codesAtOnce(people int) map[int]int {
	var wg sync.WaitGroup
	statuses := make(chan int, people)
	for range people {
		wg.Add(1)
		go func() {
			defer wg.Done()
			statuses <- c.create(emailTo(someone())).status
		}()
	}
	wg.Wait()
	close(statuses)
	count := map[int]int{}
	for s := range statuses {
		count[s]++
	}
	return count
}

// People signing in at the same moment must each get a code. One project's
// live sends take turns; they must not knock each other over.
func TestLiveCodesRequestedAtOnceAreAllAccepted(t *testing.T) {
	c := newClient(t).another(apikey.Live)
	c.topUp(ledger.MicrosPerRupee)
	if count := c.codesAtOnce(12); count[http.StatusCreated] != 12 {
		t.Fatalf("statuses = %v, want 12 accepted", count)
	}
}

func TestLiveCodesRequestedAtOnceCannotOverdrawTheWallet(t *testing.T) {
	c := newClient(t).another(apikey.Live)
	c.topUp(80_000) // enough for exactly two
	if count := c.codesAtOnce(12); count[http.StatusCreated] != 2 || count[http.StatusPaymentRequired] != 10 {
		t.Fatalf("statuses = %v, want 2 accepted and 10 refused", count)
	}
	c.wantBalance("0.00", "0.08", "0.08")
}

func TestALiveVerificationCannotSendToAPhoneYet(t *testing.T) {
	c := liveClient(t, 1)
	r := c.create(phoneOnly("+919811122233"))
	r.want(t, http.StatusForbidden, "error.code", "live_mode_unavailable", "error.param", "to.email")
	// Live email works, so the answer must not read as if nothing does.
	for _, field := range []string{"message", "suggestion"} {
		if s, _ := at(r.body, "error", field).(string); !strings.Contains(s, "email") {
			t.Errorf("%s = %q, want it to point to email", field, s)
		}
	}
	c.wantBalance("1.00", "0.00", "0.00")
}

func TestALiveCodeIsEmailedCheckedAndCharged(t *testing.T) {
	c := liveClient(t, 1)
	addr := someone()
	r := c.create(emailTo(addr))
	r.want(t, http.StatusCreated, "status", "pending", "mode", "live",
		"attempts.0.channel", "email", "attempts.0.status", "queued", "attempts.0.cost.amount", "0.04", "cost.amount", "0.04")
	verID, attID := r.body["id"].(string), attemptID(r, 0)
	c.wantBalance("0.96", "0.04", "0.04")

	p := &provider{}
	c.sendCodes(p)
	m := p.sent[attID]
	if len(m.To) != 1 || m.To[0] != addr || m.From != codesFrom {
		t.Fatalf("code email went from %q to %v", m.From, m.To)
	}
	code := codeIn(t, m)
	if len(code) != 6 {
		t.Fatalf("code %q is not 6 digits", code)
	}

	got := c.get(verID)
	got.want(t, http.StatusOK, "attempts.0.status", "sent", "cost.amount", "0.04")
	if at(got.body, "attempts", 0, "sent_at") == nil {
		t.Error("sent_at is not set")
	}
	// The code exists only in the email: never in a response.
	if strings.Contains(got.raw, code) || strings.Contains(r.raw, code) {
		t.Fatal("the code appears in an API response")
	}
	c.wantBalance("0.96", "0.00", "0.04") // charged

	wrong := "000000"
	if code == wrong {
		wrong = "111111"
	}
	c.check(verID, wrong).want(t, http.StatusOK, "valid", false, "reason", "incorrect_code")
	// The test-mode code opens nothing in live mode.
	if code != "876543" {
		c.check(verID, "876543").want(t, http.StatusOK, "valid", false)
	}
	c.check(verID, code).want(t, http.StatusOK, "valid", true,
		"verification.status", "verified", "verification.verified_to.email", addr, "verification.verified_channel", "email")
	c.check(verID, code).want(t, http.StatusOK, "valid", false, "reason", "already_verified")

	// Sent once, charged once.
	c.sendCodes(p)
	if p.tried[attID] != 1 {
		t.Fatalf("the code was offered to the provider %d times", p.tried[attID])
	}
}

func TestALiveCodeNeverStoresTheCode(t *testing.T) {
	c := liveClient(t, 1)
	r := c.create(emailTo(someone()))
	p := &provider{}
	c.sendCodes(p)
	code := codeIn(t, p.sent[attemptID(r, 0)])
	var found bool
	err := c.pool.QueryRow(context.Background(), `
		SELECT (SELECT count(*) FROM verifications v WHERE v.id = $1 AND to_jsonb(v)::text LIKE '%' || $2 || '%')
		     + (SELECT count(*) FROM verification_attempts a WHERE a.verification_id = $1 AND to_jsonb(a)::text LIKE '%' || $2 || '%')
		     + (SELECT count(*) FROM events e WHERE e.object_id = $1 AND e.data::text LIKE '%' || $2 || '%') > 0`,
		r.body["id"], code).Scan(&found)
	if err != nil {
		t.Fatal(err)
	}
	if found {
		t.Fatal("the code is stored in the database")
	}
}

func TestWithAPhoneAndAnEmailOnlyTheEmailIsUsedAndProven(t *testing.T) {
	c := liveClient(t, 1)
	addr := someone()
	r := c.create(obj{"to": obj{"phone_number": "+919811122244", "email": addr}})
	r.want(t, http.StatusCreated, "status", "pending",
		"attempts.0.channel", "sms", "attempts.0.status", "skipped", "attempts.0.reason", "channel_unavailable", "attempts.0.cost.amount", "0.00",
		"attempts.1.channel", "email", "attempts.1.status", "queued")
	p := &provider{}
	c.sendCodes(p)
	ok := c.check(r.body["id"].(string), codeIn(t, p.sent[attemptID(r, 1)]))
	ok.want(t, http.StatusOK, "valid", true, "verification.verified_to.email", addr)
	if at(ok.body, "verification", "verified_to", "phone_number") != nil {
		t.Fatalf("an unproven phone number appears in verified_to: %s", ok.raw)
	}
}

func TestAResendRepeatsTheCodeAndIsChargedAgain(t *testing.T) {
	c := liveClient(t, 1)
	r := c.create(emailTo(someone()))
	verID := r.body["id"].(string)
	p := &provider{}
	c.sendCodes(p)
	first := codeIn(t, p.sent[attemptID(r, 0)])

	// Asking again at once returns the same verification and sends nothing.
	again := c.create(emailTo(at(r.body, "to", "email").(string)))
	again.want(t, http.StatusOK, "id", verID)
	if n := len(again.body["attempts"].([]any)); n != 1 {
		t.Fatalf("%d attempts after an immediate repeat, want 1", n)
	}
	c.wantBalance("0.96", "0.00", "0.04")

	c.exec("UPDATE verifications SET last_sent_at = now() - interval '1 minute' WHERE id = $1", verID)
	re := c.do(http.MethodPost, "/v1/verifications/"+verID+"/resend", obj{})
	re.want(t, http.StatusOK, "attempts.1.status", "queued")
	c.sendCodes(p)
	if second := codeIn(t, p.sent[attemptID(re, 1)]); second != first {
		t.Fatalf("the resend carried %s, the first message %s", second, first)
	}
	c.wantBalance("0.92", "0.00", "0.08")
}

func TestACodeTheProviderRefusesFailsTheVerificationAndCostsNothing(t *testing.T) {
	c := liveClient(t, 1)
	r := c.create(emailTo(someone()))
	verID := r.body["id"].(string)
	c.sendCodes(&provider{err: &email.RejectedError{Reason: email.ReasonRejected}})

	c.get(verID).want(t, http.StatusOK, "status", "failed", "reason", "undeliverable",
		"attempts.0.status", "undelivered", "attempts.0.reason", "rejected_by_provider", "attempts.0.cost.amount", "0.00", "cost.amount", "0.00")
	c.wantBalance("1.00", "0.00", "0.00")
	c.do(http.MethodGet, "/v1/events?object_id="+verID, nil).want(t, http.StatusOK, "data.0.type", "verification.failed", "data.0.data.status", "failed")
}

func TestACodeIsRetriedBrieflyThenGivenUp(t *testing.T) {
	c := liveClient(t, 1)
	r := c.create(emailTo(someone()))
	verID, attID := r.body["id"].(string), attemptID(r, 0)
	p := &provider{err: errors.New("provider: down")}
	c.sendCodes(p)
	c.get(verID).want(t, http.StatusOK, "status", "pending", "attempts.0.status", "queued")
	c.wantBalance("0.96", "0.04", "0.04") // held while it might still go
	c.sendCodes(p)
	if p.tried[attID] != 1 {
		t.Fatal("the retry ran before it was due")
	}
	for range verify.MaxCodeSendAttempts - 1 {
		c.exec("UPDATE verification_attempts SET next_attempt_at = now() WHERE id = $1", attID)
		c.sendCodes(p)
	}
	c.get(verID).want(t, http.StatusOK, "status", "failed", "attempts.0.status", "undelivered", "attempts.0.reason", "provider_unavailable")
	c.wantBalance("1.00", "0.00", "0.00")
	if p.tried[attID] != verify.MaxCodeSendAttempts {
		t.Fatalf("offered %d times, want %d", p.tried[attID], verify.MaxCodeSendAttempts)
	}
}

func TestACodeForAnEndedVerificationIsNotSentOrCharged(t *testing.T) {
	c := liveClient(t, 1)
	canceled := c.create(emailTo(someone()))
	c.do(http.MethodPost, "/v1/verifications/"+canceled.body["id"].(string)+"/cancel", nil).want(t, http.StatusOK, "status", "canceled")
	expired := c.create(emailTo(someone()))
	c.exec("UPDATE verifications SET expires_at = now() - interval '1 second' WHERE id = $1", expired.body["id"])

	p := &provider{}
	c.sendCodes(p)
	for name, r := range map[string]reply{"canceled": canceled, "expired": expired} {
		if p.tried[attemptID(r, 0)] != 0 {
			t.Errorf("a code was sent for a %s verification", name)
		}
		c.get(r.body["id"].(string)).want(t, http.StatusOK, "status", name,
			"attempts.0.status", "skipped", "attempts.0.reason", "verification_ended", "cost.amount", "0.00")
	}
	c.wantBalance("1.00", "0.00", "0.00")
}

func TestTheDailySpendLimitCoversVerificationsAndEmailTogether(t *testing.T) {
	c := liveClient(t, 1)
	c.exec("UPDATE projects SET daily_spend_cap_micros = 100000 WHERE id = $1", c.proj.id) // 0.10 rupees
	c.mustSend(welcome(nil))                                                               // 0.05
	c.mustCreate(emailTo(someone()))                                                       // 0.04
	c.create(emailTo(someone())).want(t, http.StatusTooManyRequests, "error.code", "daily_spend_limit_reached")
	c.send(welcome(nil)).want(t, http.StatusTooManyRequests, "error.code", "daily_spend_limit_reached")
	c.wantBalance("0.91", "0.09", "0.09")
}

func TestOneProjectsCodeDoesNotOpenAnothersVerification(t *testing.T) {
	a := liveClient(t, 1)
	b := a.another(apikey.Live)
	b.topUp(ledger.MicrosPerRupee)
	addr := someone()
	ra, rb := a.create(emailTo(addr)), b.create(emailTo(addr))
	p := &provider{}
	a.sendCodes(p)
	codeA, codeB := codeIn(t, p.sent[attemptID(ra, 0)]), codeIn(t, p.sent[attemptID(rb, 0)])
	if codeA == codeB {
		t.Skip("the two random codes happen to be equal")
	}
	// Same address, different projects: each code opens only its own.
	b.check(rb.body["id"].(string), codeA).want(t, http.StatusOK, "valid", false)
	b.check(ra.body["id"].(string), codeA).want(t, http.StatusNotFound, "error.code", "verification_not_found")
	a.check(ra.body["id"].(string), codeA).want(t, http.StatusOK, "valid", true)
}

// A live code must be unpredictable: never the fixed code that test mode
// accepts, and different from one verification to the next.
func TestLiveCodesAreNotTheTestCode(t *testing.T) {
	c := liveClient(t, 1)
	p := &provider{}
	seen := map[string]bool{}
	for range 3 {
		r := c.create(obj{"to": obj{"email": someone()}, "code_length": 8})
		c.sendCodes(p)
		code := codeIn(t, p.sent[attemptID(r, 0)])
		if code == verify.TestCode(verify.AddressEmail, 8) {
			t.Fatal("a live verification was sent the test-mode code")
		}
		seen[code] = true
	}
	if len(seen) != 3 {
		t.Fatalf("3 verifications shared %d codes", len(seen))
	}
}

func TestACodeEmailSaysWhichAppItIsFor(t *testing.T) {
	c := liveClient(t, 1)
	send := func(name string) email.Message {
		t.Helper()
		c.exec("UPDATE projects SET name = $2 WHERE id = $1", c.proj.id, name)
		p := &provider{}
		r := c.create(emailTo(someone()))
		r.want(t, http.StatusCreated)
		c.sendCodes(p)
		return p.sent[attemptID(r, 0)]
	}

	m := send("Ben & Jerry's")
	code := codeIn(t, m)
	if want := code + " is your Ben & Jerry's verification code"; m.Subject != want {
		t.Errorf("subject = %q, want %q", m.Subject, want)
	}
	if !strings.Contains(m.Text, "Your Ben & Jerry's verification code is "+code) || !strings.Contains(m.Text, "Sent by Twixt for Ben & Jerry's.") {
		t.Errorf("text = %q", m.Text)
	}
	if !strings.Contains(m.HTML, "Your Ben &amp; Jerry&#39;s verification code is") {
		t.Errorf("html = %q", m.HTML)
	}

	// A name nobody chose, and one stored before names had rules, are left
	// out, and the code still goes.
	for _, name := range []string{"My first project", "Win at evil.example", "<img src=x>"} {
		m := send(name)
		if want := codeIn(t, m) + " is your verification code"; m.Subject != want {
			t.Errorf("subject for %q = %q, want %q", name, m.Subject, want)
		}
		if strings.Contains(m.Text+m.HTML, name) || strings.Contains(m.Text, "Sent by") {
			t.Errorf("the email shows %q", name)
		}
	}
}
