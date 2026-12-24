package webhook

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
	"time"
)

// The example from the Standard Webhooks specification. Matching it is
// what lets customers verify deliveries with any of its libraries.
func TestSignMatchesTheStandardWebhooksExample(t *testing.T) {
	got, err := Sign("whsec_MfKQ9r8GKYqrTwjUPD8ILPZIo2LaLaSw", "msg_p5jXN8AQM9LWM0D4loKWxJek",
		time.Unix(1614265330, 0), []byte(`{"test": 2432232314}`))
	if err != nil {
		t.Fatal(err)
	}
	if want := "v1,g0hM9SsE+OTPJTGt/tmIKtSyZlE3uFJELVlNIOLJ1OE="; got != want {
		t.Fatalf("signature = %s, want %s", got, want)
	}
}

func TestSignRejectsAMalformedSecret(t *testing.T) {
	for _, secret := range []string{"", "whsec_", "whsec_not base64!"} {
		if _, err := Sign(secret, "evt_1", time.Now(), nil); err == nil {
			t.Errorf("Sign(%q) succeeded", secret)
		}
	}
}

func TestNewSecretsAreUsableAndDistinct(t *testing.T) {
	a, _ := NewSecret()
	b, _ := NewSecret()
	if a == b {
		t.Fatal("two secrets are equal")
	}
	if _, err := Sign(a, "evt_1", time.Now(), []byte("{}")); err != nil {
		t.Fatal(err)
	}
}

func TestOnlyPublicAddressesAreAllowed(t *testing.T) {
	cases := map[string]bool{
		"93.184.216.34":          true,
		"2606:2800:220:1::1":     true,
		"127.0.0.1":              false, // loopback
		"::1":                    false,
		"10.1.2.3":               false, // private
		"172.16.0.1":             false,
		"192.168.1.1":            false,
		"169.254.169.254":        false, // cloud metadata
		"100.64.0.1":             false, // carrier-grade NAT
		"0.0.0.0":                false,
		"::":                     false,
		"fd00::1":                false, // unique local
		"fe80::1":                false, // link local
		"::ffff:10.0.0.1":        false, // private, written as IPv6
		"::ffff:169.254.169.254": false,
		"64:ff9b::a00:1":         false, // NAT64 to 10.0.0.1
		"224.0.0.1":              false, // multicast
		"255.255.255.255":        false,
	}
	for addr, want := range cases {
		if got := publicAddress(netip.MustParseAddr(addr)); got != want {
			t.Errorf("publicAddress(%s) = %v, want %v", addr, got, want)
		}
	}
}

func TestTheDeliveryClientRefusesPrivateAddresses(t *testing.T) {
	called := false
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { called = true }))
	defer srv.Close()

	_, err := newClient(false).Get(srv.URL) // the test server listens on loopback
	if !errors.Is(err, errBlockedAddress) {
		t.Fatalf("err = %v, want errBlockedAddress", err)
	}
	if called {
		t.Fatal("the request reached a private address")
	}
}

func TestTheDeliveryClientDoesNotFollowRedirects(t *testing.T) {
	followed := false
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { followed = true }))
	defer target.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusFound)
	}))
	defer srv.Close()

	res, err := newClient(true).Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close() //nolint:errcheck // test cleanup
	if res.StatusCode != http.StatusFound || followed {
		t.Fatalf("status = %d, followed = %v; a redirect must be returned, not followed", res.StatusCode, followed)
	}
}

func TestEndpointURLValidation(t *testing.T) {
	strict := &Service{}
	for raw, ok := range map[string]bool{
		"https://example.com/webhooks/twixt": true,
		"https://example.com:8443/hook?a=1":  true,
		"":                                   false,
		"example.com/hook":                   false,
		"http://example.com/hook":            false, // not TLS
		"ftp://example.com/hook":             false,
		"https://user:pass@example.com/hook": false,
		"https://example.com/hook#frag":      false,
		"https://localhost/hook":             false,
		"https://api.internal/hook":          false,
		"https://127.0.0.1/hook":             false,
		"https://10.0.0.8/hook":              false,
		"https://169.254.169.254/latest":     false,
		"https://[::1]/hook":                 false,
	} {
		if _, err := strict.validateURL(raw); (err == nil) != ok {
			t.Errorf("validateURL(%q) accepted = %v, want %v", raw, err == nil, ok)
		}
	}
	if _, err := (&Service{opts: Options{AllowPrivateTargets: true}}).validateURL("http://localhost:3000/hook"); err != nil {
		t.Errorf("development mode rejected a local URL: %v", err)
	}
}

func TestRetriesSpanAboutThreeDays(t *testing.T) {
	var total time.Duration
	for _, d := range retryDelays {
		total += d
	}
	if total < 72*time.Hour || total > 80*time.Hour {
		t.Fatalf("retries span %s, want about three days", total)
	}
}
