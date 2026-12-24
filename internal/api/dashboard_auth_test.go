package api_test

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/jackedengineer/twixt/internal/api"
	"github.com/jackedengineer/twixt/internal/id"
	"github.com/jackedengineer/twixt/internal/oauth"
)

// fakeProvider stands in for Google and GitHub. It checks what a real
// provider checks: the client secret, the redirect URI, and that the PKCE
// verifier matches the challenge the sign-in started with.
type fakeProvider struct {
	*httptest.Server
	mu sync.Mutex
	// What the provider says about whoever signs in next.
	subject, email string
	// githubID is this fake's GitHub account number, unique per test so
	// accounts linked by earlier tests do not match.
	githubID int64
	verified bool
	// challenge is the PKCE challenge the authorization step would have seen.
	challenge, redirectURI string
	exchanges              int
}

func newFakeProvider(t *testing.T) *fakeProvider {
	t.Helper()
	f := &fakeProvider{verified: true, githubID: rand.Int64()}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /token", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.exchanges++
		sum := sha256.Sum256([]byte(r.FormValue("code_verifier")))
		ok := r.FormValue("client_secret") == "provider-secret" && r.FormValue("code") == "good-code" &&
			r.FormValue("redirect_uri") == f.redirectURI &&
			base64.RawURLEncoding.EncodeToString(sum[:]) == f.challenge
		if !ok {
			// GitHub's habit: 200 with an error body.
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "bad_verification_code"})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"access_token": "provider-token"})
	})
	authed := func(h func(w http.ResponseWriter)) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer provider-token" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			f.mu.Lock()
			defer f.mu.Unlock()
			h(w)
		}
	}
	mux.HandleFunc("GET /v1/userinfo", authed(func(w http.ResponseWriter) {
		_ = json.NewEncoder(w).Encode(map[string]any{"sub": f.subject, "email": f.email, "email_verified": f.verified, "name": "Asha Rao"})
	}))
	mux.HandleFunc("GET /user", authed(func(w http.ResponseWriter) {
		_ = json.NewEncoder(w).Encode(map[string]any{"id": f.githubID, "login": "asha"})
	}))
	mux.HandleFunc("GET /user/emails", authed(func(w http.ResponseWriter) {
		_ = json.NewEncoder(w).Encode([]map[string]any{
			{"email": "old@example.com", "primary": false, "verified": true},
			{"email": f.email, "primary": true, "verified": f.verified},
		})
	}))
	f.Server = httptest.NewServer(mux)
	t.Cleanup(f.Close)
	return f
}

// visitor is a browser that has not signed in yet. It never follows
// redirects, so each step of the flow can be examined.
type visitor struct {
	t       *testing.T
	srv     *httptest.Server
	api     string
	cookies map[string]string
	fake    *fakeProvider
}

func newVisitor(t *testing.T) *visitor {
	t.Helper()
	f := newFakeProvider(t)
	at := func(p *oauth.Provider) *oauth.Provider {
		return p.WithEndpoints(f.URL+"/authorize", f.URL+"/token", f.URL)
	}
	// The server must know its own address before it starts, so it is
	// given a placeholder and the visitor rewrites it.
	srv, _ := setupDashboard(t, api.DashboardOptions{
		Origin: dashboardOrigin, InsecureCookies: true, PublicURL: "https://api.twixt.test",
		Providers: map[string]*oauth.Provider{
			"google": at(oauth.Google("client-id", "provider-secret")),
			"github": at(oauth.GitHub("client-id", "provider-secret")),
		},
	})
	return &visitor{t: t, srv: srv, api: srv.URL, cookies: map[string]string{}, fake: f}
}

func (v *visitor) get(path string) *http.Response {
	v.t.Helper()
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, v.api+path, nil)
	if err != nil {
		v.t.Fatal(err)
	}
	for name, value := range v.cookies {
		req.AddCookie(&http.Cookie{Name: name, Value: value})
	}
	c := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := c.Do(req)
	if err != nil {
		v.t.Fatal(err)
	}
	_ = res.Body.Close()
	for _, c := range res.Cookies() {
		if c.MaxAge < 0 {
			delete(v.cookies, c.Name)
		} else {
			v.cookies[c.Name] = c.Value
		}
	}
	return res
}

// start begins a sign-in and returns the state the provider would echo.
func (v *visitor) start(provider string) (state string) {
	v.t.Helper()
	res := v.get("/dashboard/auth/" + provider + "/start")
	if res.StatusCode != http.StatusFound {
		v.t.Fatalf("start = %d", res.StatusCode)
	}
	to, err := url.Parse(res.Header.Get("Location"))
	if err != nil || !strings.HasPrefix(to.String(), v.fake.URL+"/authorize?") {
		v.t.Fatalf("start redirected to %q", res.Header.Get("Location"))
	}
	q := to.Query()
	if q.Get("code_challenge_method") != "S256" || q.Get("response_type") != "code" || q.Get("client_id") != "client-id" {
		v.t.Fatalf("authorization request = %v", q)
	}
	if strings.Contains(to.RawQuery, "provider-secret") {
		v.t.Fatal("the client secret was sent through the browser")
	}
	v.fake.mu.Lock()
	v.fake.challenge, v.fake.redirectURI = q.Get("code_challenge"), q.Get("redirect_uri")
	v.fake.mu.Unlock()
	if want := "https://api.twixt.test/dashboard/auth/" + provider + "/callback"; q.Get("redirect_uri") != want {
		v.t.Fatalf("redirect_uri = %q, want %q", q.Get("redirect_uri"), want)
	}
	return q.Get("state")
}

// finish is the provider sending the browser back. It returns where the
// browser is sent next.
func (v *visitor) finish(provider, query string) string {
	v.t.Helper()
	res := v.get("/dashboard/auth/" + provider + "/callback?" + query)
	if res.StatusCode != http.StatusFound {
		v.t.Fatalf("callback = %d", res.StatusCode)
	}
	if _, still := v.cookies["twixt_oauth"]; still {
		v.t.Fatal("the state cookie outlived the attempt")
	}
	return res.Header.Get("Location")
}

func (v *visitor) signIn(provider, subject, email string) (userID string) {
	v.t.Helper()
	v.fake.mu.Lock()
	v.fake.subject, v.fake.email, v.fake.verified = subject, email, true
	v.fake.mu.Unlock()
	state := v.start(provider)
	if to := v.finish(provider, "code=good-code&state="+state); to != dashboardOrigin+"/" {
		v.t.Fatalf("sent to %q, want the dashboard", to)
	}
	return v.user()
}

// user returns the signed-in user's id, or "" when not signed in.
func (v *visitor) user() string {
	v.t.Helper()
	c := &client{t: v.t, srv: v.srv}
	var headers []string
	if tok, ok := v.cookies["twixt_session"]; ok {
		headers = []string{"Cookie", "twixt_session=" + tok}
	}
	r := c.do(http.MethodGet, "/dashboard/session", nil, headers...)
	if r.status != http.StatusOK {
		return ""
	}
	return at(r.body, "user", "id").(string)
}

func TestSigningInWithGoogleStartsASession(t *testing.T) {
	v := newVisitor(t)
	email := id.New("user") + "@example.com"
	if v.signIn("google", id.New("sub"), strings.ToUpper(email)) == "" {
		t.Fatal("not signed in")
	}
	c := &client{t: t, srv: v.srv}
	r := c.do(http.MethodGet, "/dashboard/session", nil, "Cookie", "twixt_session="+v.cookies["twixt_session"])
	r.want(t, http.StatusOK, "user.email", email, "user.name", "Asha Rao")
	if n := len(r.body["projects"].([]any)); n != 1 {
		t.Fatalf("projects = %d, want 1", n)
	}
	if strings.Contains(r.raw, "provider-token") {
		t.Fatal("the provider's token reached a response")
	}
}

func TestSigningInWithGitHubUsesThePrimaryVerifiedEmail(t *testing.T) {
	v := newVisitor(t)
	email := id.New("user") + "@example.com"
	if v.signIn("github", "ignored", email) == "" {
		t.Fatal("not signed in")
	}
	c := &client{t: t, srv: v.srv}
	c.do(http.MethodGet, "/dashboard/session", nil, "Cookie", "twixt_session="+v.cookies["twixt_session"]).
		want(t, http.StatusOK, "user.email", email, "user.name", "asha")
}

func TestTheSameProviderAccountIsTheSameUserAfterChangingEmail(t *testing.T) {
	v := newVisitor(t)
	sub := id.New("sub")
	first := v.signIn("google", sub, id.New("user")+"@example.com")
	again := v.signIn("google", sub, id.New("moved")+"@example.com")
	if first == "" || first != again {
		t.Fatalf("users = %q then %q, want the same", first, again)
	}
}

func TestTwoProvidersWithOneVerifiedEmailAreOneUser(t *testing.T) {
	v := newVisitor(t)
	email := id.New("user") + "@example.com"
	google := v.signIn("google", id.New("sub"), email)
	github := v.signIn("github", "ignored", email)
	if google == "" || google != github {
		t.Fatalf("users = %q and %q, want the same", google, github)
	}
}

func TestAnUnverifiedEmailSignsNobodyIn(t *testing.T) {
	for _, provider := range []string{"google", "github"} {
		v := newVisitor(t)
		v.fake.subject, v.fake.email, v.fake.verified = id.New("sub"), id.New("victim")+"@example.com", false
		state := v.start(provider)
		if to := v.finish(provider, "code=good-code&state="+state); to != dashboardOrigin+"/sign-in?error=email_unverified" {
			t.Fatalf("%s: sent to %q", provider, to)
		}
		if v.user() != "" {
			t.Fatalf("%s: signed in with an unverified email", provider)
		}
	}
}

// An attacker who gets a victim's browser to open a callback URL carrying
// the attacker's own code must not sign the victim in to the attacker's
// account.
func TestACallbackThisBrowserDidNotStartIsRefused(t *testing.T) {
	attacker := newVisitor(t)
	attacker.fake.subject, attacker.fake.email = id.New("sub"), id.New("attacker")+"@example.com"
	state := attacker.start("google")

	for name, victim := range map[string]map[string]string{
		"no cookie":          {},
		"another attempt":    {"twixt_oauth": "google|someone-elses-state|verifier"},
		"another provider":   {"twixt_oauth": "github|" + state + "|verifier"},
		"a malformed cookie": {"twixt_oauth": state},
	} {
		v := &visitor{t: t, srv: attacker.srv, api: attacker.api, cookies: victim, fake: attacker.fake}
		if to := v.finish("google", "code=good-code&state="+state); to != dashboardOrigin+"/sign-in?error=state_mismatch" {
			t.Fatalf("%s: sent to %q", name, to)
		}
		if v.user() != "" {
			t.Fatalf("%s: signed in", name)
		}
	}
	if attacker.fake.exchanges != 0 {
		t.Fatalf("the code was exchanged %d times before the state was checked", attacker.fake.exchanges)
	}
}

func TestAStateWorksOnlyOnce(t *testing.T) {
	v := newVisitor(t)
	v.fake.subject, v.fake.email = id.New("sub"), id.New("user")+"@example.com"
	state := v.start("google")
	v.finish("google", "code=good-code&state="+state)
	delete(v.cookies, "twixt_session")
	if to := v.finish("google", "code=good-code&state="+state); !strings.HasSuffix(to, "error=state_mismatch") {
		t.Fatalf("replay sent to %q", to)
	}
}

func TestDecliningOrABadCodeReturnsToSignInWithoutASession(t *testing.T) {
	v := newVisitor(t)
	v.fake.subject, v.fake.email = id.New("sub"), id.New("user")+"@example.com"

	state := v.start("google")
	to := v.finish("google", "error=access_denied&error_description=%3Cscript%3E&state="+state)
	if to != dashboardOrigin+"/sign-in?error=access_denied" {
		t.Fatalf("declined: sent to %q", to)
	}

	state = v.start("google")
	if to := v.finish("google", "code=stolen-code&state="+state); to != dashboardOrigin+"/sign-in?error=exchange_failed" {
		t.Fatalf("bad code: sent to %q", to)
	}
	if v.user() != "" {
		t.Fatal("signed in")
	}
}

// The browser is only ever sent to the provider or to the dashboard, never
// to an address taken from the request.
func TestSignInNeverRedirectsToAnAddressFromTheRequest(t *testing.T) {
	v := newVisitor(t)
	res := v.get("/dashboard/auth/google/start?redirect_uri=https://evil.example&next=https://evil.example&return_to=//evil.example")
	if to := res.Header.Get("Location"); strings.Contains(to, "evil.example") {
		t.Fatalf("start redirected to %q", to)
	}
	state := v.start("google")
	if to := v.finish("google", "code=good-code&next=https://evil.example&state="+state); strings.Contains(to, "evil.example") {
		t.Fatalf("callback redirected to %q", to)
	}
}

func TestOnlyConfiguredProvidersExist(t *testing.T) {
	v := newVisitor(t)
	for _, path := range []string{"/dashboard/auth/facebook/start", "/dashboard/auth/facebook/callback?code=x&state=y"} {
		if res := v.get(path); res.StatusCode != http.StatusNotFound {
			t.Fatalf("%s = %d, want 404", path, res.StatusCode)
		}
	}
	c := &client{t: t, srv: v.srv}
	r := c.do(http.MethodGet, "/dashboard/auth/providers", nil)
	r.want(t, http.StatusOK, "object", "auth_providers", "dev_sign_in", false)
	if got := r.body["providers"].([]any); len(got) != 2 || got[0] != "github" || got[1] != "google" {
		t.Fatalf("providers = %v", got)
	}
	// With development sign-in off, there is no way in without a provider.
	c.do(http.MethodPost, "/dashboard/session/dev", obj{}, "Origin", dashboardOrigin).want(t, http.StatusNotFound)
}
