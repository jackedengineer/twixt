package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jackedengineer/twixt/internal/apikey"
	"github.com/jackedengineer/twixt/internal/verify"
)

const (
	realPhone = "+919876543210"
	phoneCode = "123456" // what test mode sends to a phone
	emailCode = "876543" // what test mode sends to an email
)

// client talks to the API as one project.
type client struct {
	t    *testing.T
	srv  *httptest.Server
	pool *pgxpool.Pool
	proj project
}

func newClient(t *testing.T) *client {
	t.Helper()
	srv, pool := setup(t)
	return &client{t: t, srv: srv, pool: pool, proj: newProject(t, pool, apikey.Test)}
}

// another returns a client for a different project on the same server.
func (c *client) another(mode apikey.Mode) *client {
	return &client{t: c.t, srv: c.srv, pool: c.pool, proj: newProject(c.t, c.pool, mode)}
}

type reply struct {
	status int
	header http.Header
	raw    string
	body   map[string]any
}

func (c *client) do(method, path string, body any, headers ...string) reply {
	c.t.Helper()
	var rd io.Reader
	switch b := body.(type) {
	case nil:
	case string:
		rd = strings.NewReader(b)
	default:
		buf, err := json.Marshal(b)
		if err != nil {
			c.t.Fatal(err)
		}
		rd = bytes.NewReader(buf)
	}
	req, err := http.NewRequest(method, c.srv.URL+path, rd)
	if err != nil {
		c.t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+c.proj.key.Plaintext)
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer res.Body.Close() //nolint:errcheck // test cleanup
	raw, _ := io.ReadAll(res.Body)
	out := reply{status: res.StatusCode, header: res.Header, raw: string(raw)}
	_ = json.Unmarshal(raw, &out.body)
	return out
}

type obj = map[string]any

func (c *client) create(body obj) reply { return c.do(http.MethodPost, "/v1/verifications", body) }
func (c *client) check(id, code string) reply {
	return c.do(http.MethodPost, "/v1/verifications/"+id+"/check", obj{"code": code})
}
func (c *client) get(id string) reply { return c.do(http.MethodGet, "/v1/verifications/"+id, nil) }

// mustCreate creates a verification and returns its id.
func (c *client) mustCreate(body obj) string {
	c.t.Helper()
	r := c.create(body)
	if r.status != http.StatusCreated {
		c.t.Fatalf("create = %d %s", r.status, r.raw)
	}
	return r.body["id"].(string)
}

func (c *client) sql(query string, args ...any) {
	c.t.Helper()
	if _, err := c.pool.Exec(context.Background(), query, args...); err != nil {
		c.t.Fatal(err)
	}
}

// cooldownOver moves the last send into the past, as if time had passed.
func (c *client) cooldownOver(id string) {
	c.sql(`UPDATE verifications SET last_sent_at = last_sent_at - interval '1 minute' WHERE id = $1`, id)
}

// at digs a value out of nested JSON: at(body, "error", "code").
func at(v any, path ...any) any {
	for _, p := range path {
		switch k := p.(type) {
		case string:
			m, _ := v.(map[string]any)
			v = m[k]
		case int:
			a, _ := v.([]any)
			if k >= len(a) {
				return nil
			}
			v = a[k]
		}
	}
	return v
}

func (r reply) want(t *testing.T, status int, pairs ...any) {
	t.Helper()
	if r.status != status {
		t.Fatalf("status = %d, want %d; body %s", r.status, status, r.raw)
	}
	for i := 0; i+1 < len(pairs); i += 2 {
		path := strings.Split(pairs[i].(string), ".")
		var v any = r.body
		for _, p := range path {
			if n := strings.IndexByte("0123456789", p[0]); n >= 0 && len(p) == 1 {
				v = at(v, n)
			} else {
				v = at(v, p)
			}
		}
		if want := pairs[i+1]; v != want {
			t.Errorf("%s = %v (%T), want %v; body %s", pairs[i], v, v, want, r.raw)
		}
	}
}

func phoneOnly(n string) obj { return obj{"to": obj{"phone_number": n}} }

func TestVerificationHappyPath(t *testing.T) {
	c := newClient(t)
	created := c.create(obj{"to": obj{"phone_number": "+91 98765 43210"}, "metadata": obj{"signup_id": "su_1"}})
	created.want(t, http.StatusCreated,
		"object", "verification", "mode", "test", "status", "pending", "reason", nil,
		"to.phone_number", realPhone, "channels.0", "sms", "code_length", 6.0,
		"checks.failed", 0.0, "checks.remaining", 5.0,
		"attempts.0.channel", "sms", "attempts.0.status", "delivered", "attempts.0.object", "verification_attempt",
		"cost.amount", "0.00", "cost.currency", "INR",
		"metadata.signup_id", "su_1", "verified_to", nil, "verified_at", nil,
	)
	if strings.Contains(created.raw, phoneCode) {
		t.Fatal("the response contains the code")
	}
	if created.body["resend_available_at"] == nil || created.body["expires_at"] == nil {
		t.Errorf("missing countdown fields: %s", created.raw)
	}
	id := created.body["id"].(string)
	if !strings.HasPrefix(id, "ver_") {
		t.Errorf("id = %q", id)
	}

	c.check(id, "000000").want(t, http.StatusOK,
		"object", "verification_check", "valid", false, "reason", "incorrect_code",
		"attempts_remaining", 4.0, "verification.status", "pending")

	c.check(id, phoneCode).want(t, http.StatusOK,
		"valid", true, "reason", nil, "verification.status", "verified",
		"verification.verified_to.phone_number", realPhone, "verification.verified_channel", "sms")

	// A correct code works once.
	c.check(id, phoneCode).want(t, http.StatusOK, "valid", false, "reason", "already_verified")

	got := c.get(id)
	got.want(t, http.StatusOK, "status", "verified", "checks.failed", 1.0, "resend_available_at", nil)
	if got.body["verified_at"] == nil {
		t.Error("verified_at is not set")
	}
}

func TestEmailFallbackProvesOnlyTheEmail(t *testing.T) {
	c := newClient(t)
	r := c.create(obj{"to": obj{"phone_number": verify.TestPhoneSMSUndeliverable, "email": "Asha@Example.com"}})
	r.want(t, http.StatusCreated, "status", "pending",
		"channels.0", "sms", "channels.1", "email",
		"attempts.0.channel", "sms", "attempts.0.status", "undelivered", "attempts.0.reason", "undeliverable",
		"attempts.1.channel", "email", "attempts.1.status", "delivered",
		"to.email", "asha@example.com")
	id := r.body["id"].(string)

	// The phone never received a code, so the phone's code proves nothing.
	c.check(id, phoneCode).want(t, http.StatusOK, "valid", false, "reason", "incorrect_code")

	ok := c.check(id, emailCode)
	ok.want(t, http.StatusOK, "valid", true,
		"verification.verified_to.email", "asha@example.com", "verification.verified_channel", "email")
	if at(ok.body, "verification", "verified_to", "phone_number") != nil {
		t.Errorf("an unproven phone number appears in verified_to: %s", ok.raw)
	}
}

func TestSkippedAndUndeliverableChannels(t *testing.T) {
	c := newClient(t)
	c.create(obj{"to": obj{"phone_number": verify.TestPhoneNotOnWhatsApp}, "channels": []string{"whatsapp", "sms"}}).want(t, http.StatusCreated,
		"status", "pending",
		"attempts.0.channel", "whatsapp", "attempts.0.status", "skipped", "attempts.0.reason", "recipient_not_on_channel", "attempts.0.sent_at", nil,
		"attempts.1.channel", "sms", "attempts.1.status", "delivered")

	c.create(phoneOnly(verify.TestPhoneSMSUndeliverable)).want(t, http.StatusCreated,
		"status", "failed", "reason", "undeliverable", "attempts.0.status", "undelivered", "checks.remaining", 0.0)

	c.create(obj{"to": obj{"email": verify.TestEmailUndeliverable}}).want(t, http.StatusCreated,
		"status", "failed", "reason", "undeliverable", "attempts.0.reason", "bounced")
}

func TestBlockedVerificationsSendNothing(t *testing.T) {
	c := newClient(t)
	fraud := c.create(phoneOnly(verify.TestPhoneBlocked))
	fraud.want(t, http.StatusCreated, "status", "blocked", "reason", "suspected_fraud")
	abroad := c.create(phoneOnly("+14155552671"))
	abroad.want(t, http.StatusCreated, "status", "blocked", "reason", "country_not_allowed")
	for _, r := range []reply{fraud, abroad} {
		if n := len(r.body["attempts"].([]any)); n != 0 {
			t.Errorf("a blocked verification has %d attempts", n)
		}
	}
	c.check(fraud.body["id"].(string), phoneCode).want(t, http.StatusOK, "valid", false, "reason", "blocked")

	// The allow-list is per project.
	c.sql(`UPDATE projects SET allowed_countries = '{IN,US}' WHERE id = $1`, c.proj.id)
	c.create(phoneOnly("+14155552672")).want(t, http.StatusCreated, "status", "pending")
}

func TestFiveWrongCodesEndTheVerification(t *testing.T) {
	c := newClient(t)
	id := c.mustCreate(phoneOnly(realPhone))
	for i := 1; i <= 4; i++ {
		c.check(id, "999999").want(t, http.StatusOK, "reason", "incorrect_code", "attempts_remaining", float64(5-i))
	}
	c.check(id, "999999").want(t, http.StatusOK, "valid", false, "reason", "attempts_exhausted",
		"attempts_remaining", 0.0, "verification.status", "failed", "verification.reason", "attempts_exhausted")
	// The right code no longer helps.
	c.check(id, phoneCode).want(t, http.StatusOK, "valid", false, "reason", "attempts_exhausted")
}

func TestCreatingAgainReusesThePendingVerification(t *testing.T) {
	c := newClient(t)
	id := c.mustCreate(phoneOnly(realPhone))
	c.check(id, "999999")

	// Same phone, different email: still the same verification, and the
	// failed guess is not forgotten.
	again := c.create(obj{"to": obj{"phone_number": realPhone, "email": "other@example.com"}})
	again.want(t, http.StatusOK, "id", id, "checks.failed", 1.0)
	if n := len(again.body["attempts"].([]any)); n != 1 {
		t.Errorf("a create inside the cooldown sent again: %d attempts", n)
	}

	c.cooldownOver(id)
	resent := c.create(phoneOnly(realPhone))
	resent.want(t, http.StatusOK, "id", id)
	if n := len(resent.body["attempts"].([]any)); n != 2 {
		t.Errorf("attempts = %d after the cooldown, want 2", n)
	}

	// Once it has ended, the next create starts a new one.
	c.check(id, phoneCode).want(t, http.StatusOK, "valid", true)
	if next := c.mustCreate(phoneOnly(realPhone)); next == id {
		t.Error("a finished verification was reused")
	}
}

func TestResendLimits(t *testing.T) {
	c := newClient(t)
	id := c.mustCreate(obj{"to": obj{"phone_number": realPhone, "email": "a@example.com"}, "channels": []string{"sms", "email"}})
	resend := func(body any) reply { return c.do(http.MethodPost, "/v1/verifications/"+id+"/resend", body) }

	soon := resend(nil)
	soon.want(t, http.StatusTooManyRequests, "error.type", "rate_limit_error", "error.code", "resend_too_soon")
	if soon.header.Get("Retry-After") == "" {
		t.Error("no Retry-After header")
	}

	resend(obj{"channel": "whatsapp"}).want(t, http.StatusBadRequest, "error.code", "parameter_invalid", "error.param", "channel")

	c.cooldownOver(id)
	resend(obj{"channel": "email"}).want(t, http.StatusOK, "attempts.1.channel", "email", "attempts.1.status", "delivered")

	for range verify.MaxSends - 2 {
		c.cooldownOver(id)
		resend(nil).want(t, http.StatusOK)
	}
	c.cooldownOver(id)
	resend(nil).want(t, http.StatusTooManyRequests, "error.code", "max_sends_reached")
	c.get(id).want(t, http.StatusOK, "resend_available_at", nil, "status", "pending")
}

func TestRecipientHourlyLimit(t *testing.T) {
	c := newClient(t)
	sent := 0
	for sent < verify.MaxSendsPerRecipientPerHour {
		id := c.mustCreate(phoneOnly(realPhone))
		sent++
		for i := 1; i < verify.MaxSends && sent < verify.MaxSendsPerRecipientPerHour; i++ {
			c.cooldownOver(id)
			c.do(http.MethodPost, "/v1/verifications/"+id+"/resend", nil).want(t, http.StatusOK)
			sent++
		}
		c.do(http.MethodPost, "/v1/verifications/"+id+"/cancel", nil).want(t, http.StatusOK, "status", "canceled")
	}
	c.create(phoneOnly(realPhone)).want(t, http.StatusTooManyRequests, "error.code", "recipient_rate_limited")
	// Another recipient is unaffected.
	c.create(phoneOnly("+919876543211")).want(t, http.StatusCreated)
}

func TestCancel(t *testing.T) {
	c := newClient(t)
	id := c.mustCreate(phoneOnly(realPhone))
	cancel := func() reply { return c.do(http.MethodPost, "/v1/verifications/"+id+"/cancel", nil) }

	cancel().want(t, http.StatusOK, "status", "canceled", "reason", "canceled_by_customer")
	cancel().want(t, http.StatusOK, "status", "canceled") // safe to repeat
	c.check(id, phoneCode).want(t, http.StatusOK, "valid", false, "reason", "canceled")
	c.do(http.MethodPost, "/v1/verifications/"+id+"/resend", nil).want(t, http.StatusConflict,
		"error.type", "conflict_error", "error.code", "verification_not_pending")

	done := c.mustCreate(phoneOnly(realPhone))
	c.check(done, phoneCode)
	c.do(http.MethodPost, "/v1/verifications/"+done+"/cancel", nil).want(t, http.StatusConflict, "error.code", "verification_not_pending")
}

func TestExpiry(t *testing.T) {
	c := newClient(t)
	id := c.mustCreate(obj{"to": obj{"phone_number": realPhone}, "expires_in": 60})
	c.sql(`UPDATE verifications SET expires_at = now() - interval '1 second' WHERE id = $1`, id)

	c.check(id, phoneCode).want(t, http.StatusOK, "valid", false, "reason", "expired", "verification.status", "expired")
	c.get(id).want(t, http.StatusOK, "status", "expired", "reason", "ttl_elapsed")
	if next := c.mustCreate(phoneOnly(realPhone)); next == id {
		t.Error("an expired verification was reused")
	}
}

func TestOneProjectCannotTouchAnothersVerification(t *testing.T) {
	c := newClient(t)
	other := c.another(apikey.Test)
	id := c.mustCreate(phoneOnly(realPhone))

	for name, r := range map[string]reply{
		"get":    other.get(id),
		"check":  other.check(id, phoneCode),
		"resend": other.do(http.MethodPost, "/v1/verifications/"+id+"/resend", nil),
		"cancel": other.do(http.MethodPost, "/v1/verifications/"+id+"/cancel", nil),
	} {
		if r.status != http.StatusNotFound || at(r.body, "error", "code") != "verification_not_found" {
			t.Errorf("%s by another project = %d %s, want 404 verification_not_found", name, r.status, r.raw)
		}
	}
	list := other.do(http.MethodGet, "/v1/verifications", nil)
	list.want(t, http.StatusOK, "object", "list", "has_more", false)
	if n := len(list.body["data"].([]any)); n != 0 {
		t.Errorf("another project's list has %d verifications", n)
	}
	// The owner's verification is untouched: still pending, no guesses used.
	c.get(id).want(t, http.StatusOK, "status", "pending", "checks.failed", 0.0)
	// And the same recipient in another project is a separate verification.
	if theirs := other.mustCreate(phoneOnly(realPhone)); theirs == id {
		t.Error("two projects share a verification")
	}
}

func TestListPagesNewestFirst(t *testing.T) {
	c := newClient(t)
	var ids []string
	for _, n := range []string{"+919876543210", "+919876543211", "+919876543212"} {
		ids = append(ids, c.mustCreate(phoneOnly(n)))
	}
	c.check(ids[0], phoneCode)

	first := c.do(http.MethodGet, "/v1/verifications?limit=2", nil)
	first.want(t, http.StatusOK, "has_more", true, "data.0.id", ids[2], "data.1.id", ids[1], "data.0.attempts.0.status", "delivered")
	second := c.do(http.MethodGet, "/v1/verifications?limit=2&starting_after="+ids[1], nil)
	second.want(t, http.StatusOK, "has_more", false, "data.0.id", ids[0])
	if n := len(second.body["data"].([]any)); n != 1 {
		t.Errorf("second page has %d, want 1", n)
	}

	verified := c.do(http.MethodGet, "/v1/verifications?status=verified", nil)
	verified.want(t, http.StatusOK, "data.0.id", ids[0])
	if n := len(verified.body["data"].([]any)); n != 1 {
		t.Errorf("status filter returned %d, want 1", n)
	}

	c.do(http.MethodGet, "/v1/verifications?limit=0", nil).want(t, http.StatusBadRequest, "error.param", "limit")
	c.do(http.MethodGet, "/v1/verifications?status=done", nil).want(t, http.StatusBadRequest, "error.param", "status")
	c.do(http.MethodGet, "/v1/verifications?starting_after=ver_nope", nil).want(t, http.StatusBadRequest, "error.param", "starting_after")
}

func TestInvalidRequestsSayWhatToFix(t *testing.T) {
	c := newClient(t)
	id := c.mustCreate(phoneOnly(realPhone))
	cases := []struct {
		name        string
		path        string
		body        any
		code, param string
	}{
		{"no recipient", "", obj{}, "parameter_missing", "to"},
		{"empty body", "", nil, "parameter_missing", "to"},
		{"national format", "", phoneOnly("9876543210"), "invalid_phone_number", "to.phone_number"},
		{"not a number", "", phoneOnly("+9112"), "invalid_phone_number", "to.phone_number"},
		{"bad email", "", obj{"to": obj{"email": "asha@"}}, "invalid_email", "to.email"},
		{"display name", "", obj{"to": obj{"email": "Asha <asha@example.com>"}}, "invalid_email", "to.email"},
		{"unknown channel", "", obj{"to": obj{"phone_number": realPhone}, "channels": []string{"fax"}}, "parameter_invalid", "channels[0]"},
		{"repeated channel", "", obj{"to": obj{"phone_number": realPhone}, "channels": []string{"sms", "sms"}}, "parameter_invalid", "channels[1]"},
		{"channel without address", "", obj{"to": obj{"phone_number": realPhone}, "channels": []string{"sms", "email"}}, "parameter_invalid", "channels[1]"},
		{"address without channel", "", obj{"to": obj{"phone_number": realPhone, "email": "a@example.com"}, "channels": []string{"sms"}}, "parameter_invalid", "channels"},
		{"short code", "", obj{"to": obj{"phone_number": realPhone}, "code_length": 3}, "parameter_invalid", "code_length"},
		{"long lifetime", "", obj{"to": obj{"phone_number": realPhone}, "expires_in": 601}, "parameter_invalid", "expires_in"},
		{"misspelled field", "", obj{"to": obj{"phone": realPhone}}, "parameter_unknown", "phone"},
		{"wrong type", "", obj{"to": "someone"}, "parameter_invalid", "to"},
		{"not json", "", "{", "invalid_json", ""},
		{"letters in code", "/" + id + "/check", obj{"code": "12a456"}, "parameter_invalid", "code"},
		{"missing code", "/" + id + "/check", obj{}, "parameter_invalid", "code"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := c.do(http.MethodPost, "/v1/verifications"+tc.path, tc.body)
			if r.status != http.StatusBadRequest || at(r.body, "error", "code") != tc.code {
				t.Fatalf("got %d %s, want 400 %s", r.status, r.raw, tc.code)
			}
			if got, _ := at(r.body, "error", "param").(string); got != tc.param {
				t.Errorf("param = %q, want %q", got, tc.param)
			}
			if s, _ := at(r.body, "error", "suggestion").(string); s == "" {
				t.Error("no suggestion")
			}
		})
	}
	// None of that used up a guess.
	c.get(id).want(t, http.StatusOK, "checks.failed", 0.0)
	c.get("ver_missing").want(t, http.StatusNotFound, "error.code", "verification_not_found")
}

func TestLiveModeIsNotAvailableYet(t *testing.T) {
	c := newClient(t)
	live := c.another(apikey.Live)
	live.create(phoneOnly(realPhone)).want(t, http.StatusForbidden,
		"error.type", "permission_error", "error.code", "live_mode_unavailable")
}

func TestARetriedCheckReturnsTheOriginalAnswer(t *testing.T) {
	c := newClient(t)
	id := c.mustCreate(phoneOnly(realPhone))
	check := func() reply {
		return c.do(http.MethodPost, "/v1/verifications/"+id+"/check", obj{"code": phoneCode}, "Idempotency-Key", "check-1")
	}
	check().want(t, http.StatusOK, "valid", true)
	// Without the key this would be "already_verified"; with it, a client
	// that lost the first response still learns the user got it right.
	again := check()
	again.want(t, http.StatusOK, "valid", true)
	if again.header.Get("Idempotent-Replayed") != "true" {
		t.Error("the retry was not a replay")
	}
}

func TestConcurrentCreatesShareOneVerification(t *testing.T) {
	c := newClient(t)
	const n = 12
	replies := make([]reply, n)
	done := make(chan struct{})
	for i := range n {
		go func() {
			replies[i] = c.create(phoneOnly(realPhone))
			done <- struct{}{}
		}()
	}
	for range n {
		<-done
	}

	ids, created := map[string]bool{}, 0
	for _, r := range replies {
		if r.status != http.StatusCreated && r.status != http.StatusOK {
			t.Fatalf("unexpected reply %d %s", r.status, r.raw)
		}
		if r.status == http.StatusCreated {
			created++
		}
		ids[r.body["id"].(string)] = true
	}
	if len(ids) != 1 || created != 1 {
		t.Errorf("%d verifications, %d created; want 1 and 1", len(ids), created)
	}
	for id := range ids {
		got := c.get(id)
		if sends := len(got.body["attempts"].([]any)); sends != 1 {
			t.Errorf("%d messages sent for one recipient, want 1", sends)
		}
	}
}
