package api_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/jackedengineer/twixt/internal/apikey"
	"github.com/jackedengineer/twixt/internal/email"
)

func welcome(extra obj) obj {
	body := obj{
		"from":    "Acme <login@acme.example>",
		"to":      "Asha@Example.com",
		"subject": "Welcome",
		"html":    "<p>Hello</p>",
	}
	for k, v := range extra {
		body[k] = v
	}
	return body
}

func (c *client) send(body obj) reply { return c.do(http.MethodPost, "/v1/emails", body) }

func (c *client) mustSend(body obj) string {
	c.t.Helper()
	r := c.send(body)
	if r.status != http.StatusCreated {
		c.t.Fatalf("send = %d %s", r.status, r.raw)
	}
	return r.body["id"].(string)
}

func eventTypes(r reply) string {
	var types []string
	for _, e := range r.body["events"].([]any) {
		ev := e.(map[string]any)
		s := ev["type"].(string)
		if rcpt, ok := ev["recipient"].(string); ok {
			s += ":" + rcpt
		}
		types = append(types, s)
	}
	return strings.Join(types, " ")
}

func TestSendEmail(t *testing.T) {
	c := newClient(t)
	sent := c.send(welcome(obj{
		"text": "Hello", "reply_to": "help@acme.example", "tags": []string{"welcome"},
		"metadata": obj{"user_id": "u_1"}, "headers": obj{"X-Entity-Ref-ID": "abc"},
	}))
	sent.want(t, http.StatusCreated,
		"object", "email", "mode", "test", "status", "delivered",
		"from", `"Acme" <login@acme.example>`, "to.0", "asha@example.com", "reply_to.0", "help@acme.example",
		"subject", "Welcome", "tags.0", "welcome", "metadata.user_id", "u_1",
		"events.0.object", "email_event", "events.0.recipient", nil)
	if got, want := eventTypes(sent), "email.queued email.sent email.delivered:asha@example.com"; got != want {
		t.Errorf("events = %q, want %q", got, want)
	}
	if strings.Contains(sent.raw, "<p>Hello</p>") {
		t.Error("the email object carries the body")
	}
	id := sent.body["id"].(string)
	if !strings.HasPrefix(id, "em_") {
		t.Errorf("id = %q", id)
	}

	c.do(http.MethodGet, "/v1/emails/"+id, nil).want(t, http.StatusOK, "id", id, "status", "delivered")
	c.do(http.MethodGet, "/v1/emails/"+id+"/content", nil).want(t, http.StatusOK,
		"object", "email_content", "email_id", id, "html", "<p>Hello</p>", "text", "Hello", "headers.X-Entity-Ref-ID", "abc")
}

func TestEachRecipientHasItsOwnOutcome(t *testing.T) {
	c := newClient(t)
	r := c.send(welcome(obj{
		"to":  []string{"asha@example.com", email.TestRecipientBounce},
		"cc":  "Ravi <ravi@example.com>",
		"bcc": []string{"asha@example.com"}, // already a recipient: delivered once
	}))
	r.want(t, http.StatusCreated, "status", "bounced", "cc.0", `"Ravi" <ravi@example.com>`,
		"events.3.type", "email.bounced", "events.3.recipient", email.TestRecipientBounce,
		"events.3.bounce.type", "permanent", "events.3.bounce.reason", "mailbox_not_found",
		"events.3.bounce.smtp_response", "550 5.1.1 user unknown")
	want := "email.queued email.sent email.delivered:asha@example.com email.bounced:" + email.TestRecipientBounce + " email.delivered:ravi@example.com"
	if got := eventTypes(r); got != want {
		t.Errorf("events = %q\n          want %q", got, want)
	}
	if s, _ := at(r.body, "events", 3, "bounce", "suggestion").(string); s == "" {
		t.Error("the bounce has no suggestion")
	}

	// A complaint outranks a bounce in the summary status.
	spam := c.send(welcome(obj{"to": []string{email.TestRecipientBounce, email.TestRecipientComplaint}}))
	spam.want(t, http.StatusCreated, "status", "complained", "events.4.type", "email.complained", "events.4.complaint.type", "abuse")
}

func TestOneProjectCannotReadAnothersEmail(t *testing.T) {
	c := newClient(t)
	other := c.another(apikey.Test)
	id := c.mustSend(welcome(nil))

	for _, path := range []string{"/v1/emails/" + id, "/v1/emails/" + id + "/content"} {
		r := other.do(http.MethodGet, path, nil)
		if r.status != http.StatusNotFound || at(r.body, "error", "code") != "email_not_found" {
			t.Errorf("GET %s by another project = %d %s, want 404 email_not_found", path, r.status, r.raw)
		}
		if strings.Contains(r.raw, "Hello") || strings.Contains(r.raw, "asha") {
			t.Errorf("another project's response leaks content: %s", r.raw)
		}
	}
	list := other.do(http.MethodGet, "/v1/emails", nil)
	list.want(t, http.StatusOK, "object", "list", "has_more", false)
	if n := len(list.body["data"].([]any)); n != 0 {
		t.Errorf("another project's list has %d emails", n)
	}
	other.do(http.MethodGet, "/v1/emails?starting_after="+id, nil).want(t, http.StatusBadRequest, "error.param", "starting_after")
}

func TestListEmailsPagesNewestFirst(t *testing.T) {
	c := newClient(t)
	ids := []string{
		c.mustSend(welcome(nil)),
		c.mustSend(welcome(obj{"to": email.TestRecipientBounce})),
		c.mustSend(welcome(nil)),
	}
	first := c.do(http.MethodGet, "/v1/emails?limit=2", nil)
	first.want(t, http.StatusOK, "has_more", true, "data.0.id", ids[2], "data.1.id", ids[1], "data.0.events.0.type", "email.queued")
	c.do(http.MethodGet, "/v1/emails?limit=2&starting_after="+ids[1], nil).want(t, http.StatusOK, "has_more", false, "data.0.id", ids[0])

	bounced := c.do(http.MethodGet, "/v1/emails?status=bounced", nil)
	bounced.want(t, http.StatusOK, "data.0.id", ids[1])
	if n := len(bounced.body["data"].([]any)); n != 1 {
		t.Errorf("status filter returned %d, want 1", n)
	}
	c.do(http.MethodGet, "/v1/emails?status=opened", nil).want(t, http.StatusBadRequest, "error.param", "status")
	c.do(http.MethodGet, "/v1/emails?limit=101", nil).want(t, http.StatusBadRequest, "error.param", "limit")
}

func TestInvalidEmailsSayWhatToFix(t *testing.T) {
	c := newClient(t)
	many := make([]string, 51)
	for i := range many {
		many[i] = "user" + strings.Repeat("x", i) + "@example.com"
	}
	without := func(key string) obj { b := welcome(nil); delete(b, key); return b }
	cases := []struct {
		name        string
		body        any
		code, param string
	}{
		{"no from", without("from"), "parameter_missing", "from"},
		{"bad from", welcome(obj{"from": "Acme"}), "invalid_email", "from"},
		{"no to", without("to"), "parameter_missing", "to"},
		{"empty to", welcome(obj{"to": []string{}}), "parameter_missing", "to"},
		{"to is a number", welcome(obj{"to": 5}), "parameter_invalid", "to"},
		{"bad recipient", welcome(obj{"to": []string{"asha@example.com", "nope"}}), "invalid_email", "to[1]"},
		{"bad cc", welcome(obj{"cc": "ravi@localhost"}), "invalid_email", "cc[0]"},
		{"too many recipients", welcome(obj{"to": many}), "parameter_invalid", "to"},
		{"no subject", without("subject"), "parameter_missing", "subject"},
		{"multi-line subject", welcome(obj{"subject": "Hi\r\nBcc: x@evil.example"}), "parameter_invalid", "subject"},
		{"no body", without("html"), "parameter_missing", "html"},
		{"reserved header", welcome(obj{"headers": obj{"Bcc": "x@evil.example"}}), "parameter_invalid", "headers.Bcc"},
		{"header injection", welcome(obj{"headers": obj{"X-Ref": "a\r\nBcc: x@evil.example"}}), "parameter_invalid", "headers.X-Ref"},
		{"bad header name", welcome(obj{"headers": obj{"X Ref": "a"}}), "parameter_invalid", "headers"},
		{"bad tag", welcome(obj{"tags": []string{"ok", "not ok"}}), "parameter_invalid", "tags[1]"},
		{"repeated tag", welcome(obj{"tags": []string{"a", "a"}}), "parameter_invalid", "tags[1]"},
		{"unknown field", welcome(obj{"attachments": []string{}}), "parameter_unknown", "attachments"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := c.do(http.MethodPost, "/v1/emails", tc.body)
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
	// Nothing invalid was stored.
	list := c.do(http.MethodGet, "/v1/emails", nil)
	if n := len(list.body["data"].([]any)); n != 0 {
		t.Errorf("%d emails were stored from invalid requests", n)
	}
	c.do(http.MethodGet, "/v1/emails/em_missing", nil).want(t, http.StatusNotFound, "error.code", "email_not_found")
}

func TestLiveEmailIsNotAvailableYet(t *testing.T) {
	c := newClient(t)
	c.another(apikey.Live).send(welcome(nil)).want(t, http.StatusForbidden, "error.code", "live_mode_unavailable")
}

func TestARetriedSendDoesNotSendTwice(t *testing.T) {
	c := newClient(t)
	send := func() reply {
		return c.do(http.MethodPost, "/v1/emails", welcome(nil), "Idempotency-Key", "welcome-u1")
	}
	first, second := send(), send()
	first.want(t, http.StatusCreated)
	second.want(t, http.StatusCreated, "id", first.body["id"])
	if second.header.Get("Idempotent-Replayed") != "true" {
		t.Error("the retry was not a replay")
	}
	list := c.do(http.MethodGet, "/v1/emails", nil)
	if n := len(list.body["data"].([]any)); n != 1 {
		t.Errorf("%d emails exist after a retried send, want 1", n)
	}
}
