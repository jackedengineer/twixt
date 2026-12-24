package api_test

import (
	"net/http"
	"regexp"
	"testing"
	"time"
)

var timestamp = regexp.MustCompile(`"(\d{4}-\d{2}-\d{2}T[^"]*)"`)

// Every timestamp the API returns is UTC and ends in Z, whatever zone the
// server runs in. A server in India must not answer "...+05:30".
func TestTimestampsAreUTC(t *testing.T) {
	india, err := time.LoadLocation("Asia/Kolkata")
	if err != nil {
		t.Fatal(err)
	}
	was := time.Local
	time.Local = india
	t.Cleanup(func() { time.Local = was })

	c := liveClient(t, 1)
	b := signIn(t, c)
	v := c.create(emailTo(someone()))
	mail := c.send(welcome(nil))
	c.deliver(&provider{})
	c.sendCodes(&provider{})
	domain := c.do(http.MethodPost, "/v1/domains", obj{"name": uniqueDomain()})
	hook := c.do(http.MethodPost, "/v1/webhook_endpoints", obj{"url": "https://example.com/hook"})
	sup := c.do(http.MethodPost, "/v1/suppressions", obj{"email": someone()})

	seen := 0
	for name, r := range map[string]reply{
		"verification":         c.do(http.MethodGet, "/v1/verifications/"+v.body["id"].(string), nil),
		"verification list":    c.do(http.MethodGet, "/v1/verifications", nil),
		"email":                c.do(http.MethodGet, "/v1/emails/"+mail.body["id"].(string), nil),
		"events":               c.do(http.MethodGet, "/v1/events", nil),
		"balance activity":     c.activity(""),
		"domain":               domain,
		"webhook endpoint":     hook,
		"suppression":          sup,
		"session":              b.do(http.MethodGet, "/session", nil),
		"dashboard api keys":   b.do(http.MethodGet, b.in("test", "/api_keys"), nil),
		"created verification": v,
	} {
		if r.status >= 300 {
			t.Fatalf("%s: status %d: %s", name, r.status, r.raw)
		}
		for _, m := range timestamp.FindAllStringSubmatch(r.raw, -1) {
			seen++
			at, err := time.Parse(time.RFC3339Nano, m[1])
			if err != nil {
				t.Errorf("%s: %q is not an RFC 3339 timestamp", name, m[1])
				continue
			}
			if m[1][len(m[1])-1] != 'Z' {
				t.Errorf("%s: %q is not written in UTC", name, m[1])
			}
			if d := time.Since(at); d < -24*time.Hour*40 || d > time.Hour {
				t.Errorf("%s: %q is not a plausible time", name, m[1])
			}
		}
	}
	if seen < 20 {
		t.Fatalf("only %d timestamps checked; the test is not looking at real responses", seen)
	}
}
