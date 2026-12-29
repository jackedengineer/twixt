package api_test

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jackedengineer/twixt/internal/api"
	"github.com/jackedengineer/twixt/internal/apikey"
	"github.com/jackedengineer/twixt/internal/id"
	"github.com/jackedengineer/twixt/internal/session"
	"github.com/jackedengineer/twixt/internal/store"
)

// browser is a person using the dashboard: it holds a session cookie and
// sends the dashboard's Origin, as a real browser on that site would.
type browser struct {
	*client
	cookie  *http.Cookie
	origin  string
	project string // the user's first project
}

func (b *browser) do(method, path string, body any) reply {
	b.t.Helper()
	var headers []string
	if b.origin != "" {
		headers = append(headers, "Origin", b.origin)
	}
	if b.cookie != nil {
		headers = append(headers, "Cookie", b.cookie.Name+"="+b.cookie.Value)
	}
	return b.client.do(method, "/dashboard"+path, body, headers...)
}

// in returns a path inside one of the user's projects.
func (b *browser) in(mode, path string) string {
	return "/projects/" + b.project + "/" + mode + path
}

func cookieFrom(r reply) *http.Cookie {
	res := http.Response{Header: r.header}
	for _, c := range res.Cookies() {
		if c.Name == "twixt_session" {
			return c
		}
	}
	return nil
}

func signIn(t *testing.T, c *client) *browser {
	t.Helper()
	b := &browser{client: c, origin: dashboardOrigin}
	r := b.do(http.MethodPost, "/session/dev", obj{"email": id.New("user") + "@example.com"})
	r.want(t, http.StatusCreated, "object", "session")
	if b.cookie = cookieFrom(r); b.cookie == nil {
		t.Fatalf("no session cookie: %v", r.header)
	}
	b.project = at(r.body, "projects", 0, "id").(string)
	return b
}

func TestSigningInStartsASessionWithAFirstProject(t *testing.T) {
	b := signIn(t, newClient(t))
	if !b.cookie.HttpOnly || b.cookie.SameSite != http.SameSiteLaxMode || b.cookie.Path != "/" {
		t.Fatalf("cookie = %+v", b.cookie)
	}
	r := b.do(http.MethodGet, "/session", nil)
	r.want(t, http.StatusOK, "object", "session", "user.object", "user")
	if n := len(r.body["projects"].([]any)); n != 1 {
		t.Fatalf("projects = %d, want 1", n)
	}
	if strings.Contains(r.raw, b.cookie.Value) {
		t.Fatal("the session token appears in a response body")
	}

	// Only a hash of the token is stored.
	var stored, byHash int
	row := b.pool.QueryRow(context.Background(),
		`SELECT count(*) FILTER (WHERE token_hash = $1::bytea), count(*) FILTER (WHERE token_hash = sha256($1::bytea)) FROM sessions`, b.cookie.Value)
	if err := row.Scan(&stored, &byHash); err != nil || stored != 0 || byHash != 1 {
		t.Fatalf("stored plain = %d, by hash = %d, err = %v", stored, byHash, err)
	}
}

func TestSigningInAgainKeepsTheSameProjects(t *testing.T) {
	c := newClient(t)
	b := &browser{client: c, origin: dashboardOrigin}
	email := id.New("user") + "@Example.com" // case does not make a new user
	first := b.do(http.MethodPost, "/session/dev", obj{"email": email})
	second := b.do(http.MethodPost, "/session/dev", obj{"email": strings.ToLower(email)})
	if at(first.body, "user", "id") != at(second.body, "user", "id") || at(first.body, "projects", 0, "id") != at(second.body, "projects", 0, "id") {
		t.Fatalf("second sign-in differs: %s vs %s", first.raw, second.raw)
	}
	b.do(http.MethodPost, "/session/dev", obj{"email": "not an address"}).want(t, http.StatusBadRequest, "error.param", "email")
}

func TestDashboardRoutesNeedASession(t *testing.T) {
	c := newClient(t)
	b := signIn(t, c)
	path := b.in("test", "/verifications")

	anonymous := &browser{client: c, origin: dashboardOrigin}
	anonymous.do(http.MethodGet, "/session", nil).want(t, http.StatusUnauthorized, "error.code", "session_required")
	anonymous.do(http.MethodGet, path, nil).want(t, http.StatusUnauthorized, "error.code", "session_required")

	forged := &browser{client: c, origin: dashboardOrigin, cookie: &http.Cookie{Name: "twixt_session", Value: "made-up"}}
	forged.do(http.MethodGet, path, nil).want(t, http.StatusUnauthorized, "error.code", "session_required")

	// An API key does not open the dashboard, and a session does not open the API.
	c.do(http.MethodGet, "/dashboard/session", nil).want(t, http.StatusUnauthorized, "error.code", "session_required")
	r := (&client{t: t, srv: c.srv, pool: c.pool}).do(http.MethodGet, "/v1/whoami", nil, "Cookie", b.cookie.Name+"="+b.cookie.Value, "Authorization", "")
	r.want(t, http.StatusUnauthorized, "error.code", "missing_api_key")

	b.do(http.MethodGet, path, nil).want(t, http.StatusOK, "object", "list")
}

func TestSignOutAndExpiryEndTheSession(t *testing.T) {
	c := newClient(t)
	b := signIn(t, c)
	b.do(http.MethodDelete, "/session", nil).want(t, http.StatusOK, "deleted", true)
	b.do(http.MethodGet, "/session", nil).want(t, http.StatusUnauthorized, "error.code", "session_required")

	b = signIn(t, c)
	b.sql(`UPDATE sessions SET expires_at = now() - interval '1 second' WHERE token_hash = sha256($1::bytea)`, b.cookie.Value)
	b.do(http.MethodGet, "/session", nil).want(t, http.StatusUnauthorized, "error.code", "session_required")
}

// Another website can make a signed-in browser send requests with the
// cookie attached. Changes are accepted only from the dashboard's origin.
func TestChangesFromAnotherSiteAreRefused(t *testing.T) {
	c := newClient(t)
	b := signIn(t, c)
	for _, origin := range []string{"https://evil.example", "", "null", dashboardOrigin + ".evil.example"} {
		attacker := &browser{client: c, cookie: b.cookie, origin: origin, project: b.project}
		attacker.do(http.MethodPost, attacker.in("test", "/api_keys"), obj{"name": "stolen"}).want(t, http.StatusForbidden, "error.code", "origin_not_allowed")
		attacker.do(http.MethodDelete, "/session", nil).want(t, http.StatusForbidden, "error.code", "origin_not_allowed")
		attacker.do(http.MethodPost, "/session/dev", obj{}).want(t, http.StatusForbidden, "error.code", "origin_not_allowed")
		// A cross-site read is not given permission to see the response.
		r := attacker.do(http.MethodGet, "/session", nil)
		if got := r.header.Get("Access-Control-Allow-Origin"); got != "" {
			t.Fatalf("origin %q was allowed to read: %q", origin, got)
		}
	}
	if n := len(b.do(http.MethodGet, b.in("test", "/api_keys"), nil).body["data"].([]any)); n != 0 {
		t.Fatalf("a refused request created %d keys", n)
	}
	b.do(http.MethodGet, "/session", nil).want(t, http.StatusOK)
}

func TestTheDashboardOriginMayCallAcrossHosts(t *testing.T) {
	c := newClient(t)
	preflight := func(origin string) reply {
		return c.do(http.MethodOptions, "/dashboard/session", nil, "Origin", origin, "Access-Control-Request-Method", "DELETE", "Authorization", "")
	}
	ok := preflight(dashboardOrigin)
	if ok.status != http.StatusNoContent || ok.header.Get("Access-Control-Allow-Origin") != dashboardOrigin ||
		ok.header.Get("Access-Control-Allow-Credentials") != "true" || !strings.Contains(ok.header.Get("Access-Control-Allow-Methods"), "DELETE") {
		t.Fatalf("preflight = %d %v", ok.status, ok.header)
	}
	if other := preflight("https://evil.example"); other.header.Get("Access-Control-Allow-Origin") != "" {
		t.Fatalf("another origin passed preflight: %v", other.header)
	}
}

func TestAUserSeesOnlyTheirOwnProjects(t *testing.T) {
	c := newClient(t)
	a, b := signIn(t, c), signIn(t, c)
	key := a.do(http.MethodPost, a.in("test", "/api_keys"), obj{"name": "a's key"})
	key.want(t, http.StatusCreated)

	// b asks for a's project by id.
	theirs := "/projects/" + a.project + "/test"
	b.do(http.MethodGet, theirs+"/verifications", nil).want(t, http.StatusNotFound, "error.code", "project_not_found")
	b.do(http.MethodGet, theirs+"/api_keys", nil).want(t, http.StatusNotFound, "error.code", "project_not_found")
	b.do(http.MethodPost, theirs+"/api_keys", obj{"name": "x"}).want(t, http.StatusNotFound, "error.code", "project_not_found")
	// b uses their own project to reach a's key by id.
	b.do(http.MethodPost, b.in("test", "/api_keys/"+key.body["id"].(string)+"/revoke"), nil).want(t, http.StatusNotFound, "error.code", "api_key_not_found")
	b.do(http.MethodGet, "/projects/proj_missing/test/verifications", nil).want(t, http.StatusNotFound, "error.code", "project_not_found")
	b.do(http.MethodGet, b.in("staging", "/verifications"), nil).want(t, http.StatusNotFound)

	if r := a.do(http.MethodGet, a.in("test", "/api_keys"), nil); at(r.body, "data", 0, "revoked_at") != nil {
		t.Fatalf("another user revoked the key: %s", r.raw)
	}
}

func TestTheDashboardShowsWhatTheAPIRecorded(t *testing.T) {
	c := newClient(t) // has a project and a test key
	b := signIn(t, c)
	b.sql(`INSERT INTO organization_members (organization_id, user_id) SELECT $1, user_id FROM sessions WHERE token_hash = sha256($2::bytea)`, c.proj.orgID, b.cookie.Value)
	b.project = c.proj.id

	ver := c.mustCreate(phoneOnly(realPhone))
	mail := c.mustSend(welcome(nil))

	b.do(http.MethodGet, b.in("test", "/verifications/"+ver), nil).want(t, http.StatusOK, "id", ver, "status", "pending")
	b.do(http.MethodGet, b.in("test", "/emails/"+mail), nil).want(t, http.StatusOK, "id", mail)
	b.do(http.MethodGet, b.in("test", "/emails/"+mail+"/content"), nil).want(t, http.StatusOK, "object", "email_content")
	if r := b.do(http.MethodGet, b.in("test", "/events?object_id="+ver), nil); typesOf(r) != "verification.created" {
		t.Fatalf("events = %s", r.raw)
	}
	// Test and live data are separate.
	b.do(http.MethodGet, b.in("live", "/verifications/"+ver), nil).want(t, http.StatusNotFound)

	// The dashboard reads; it does not send or act on messages.
	for _, path := range []string{"/verifications", "/emails", "/verifications/" + ver + "/check", "/verifications/" + ver + "/cancel"} {
		if r := b.do(http.MethodPost, b.in("test", path), obj{}); r.status != http.StatusMethodNotAllowed && r.status != http.StatusNotFound {
			t.Fatalf("POST %s = %d %s", path, r.status, r.raw)
		}
	}
	// Webhook endpoints can be managed.
	ep := b.do(http.MethodPost, b.in("test", "/webhook_endpoints"), obj{"url": "https://example.com/hook"})
	ep.want(t, http.StatusCreated, "object", "webhook_endpoint")
	c.do(http.MethodGet, "/v1/webhook_endpoints/"+ep.body["id"].(string), nil).want(t, http.StatusOK)
}

func TestAPIKeysFromTheDashboard(t *testing.T) {
	c := newClient(t)
	b := signIn(t, c)
	keys := b.in("test", "/api_keys")

	b.do(http.MethodPost, keys, obj{"name": "  "}).want(t, http.StatusBadRequest, "error.param", "name")
	created := b.do(http.MethodPost, keys, obj{"name": "Production API server"})
	created.want(t, http.StatusCreated, "object", "api_key", "name", "Production API server", "mode", "test")
	secret, keyID := created.body["secret"].(string), created.body["id"].(string)
	if !strings.HasPrefix(secret, "sk_test_") || !strings.HasSuffix(secret, created.body["last_four"].(string)) {
		t.Fatal("the new key is not a test key ending in last_four")
	}

	// The secret is shown once.
	list := b.do(http.MethodGet, keys, nil)
	list.want(t, http.StatusOK, "object", "list")
	if strings.Contains(list.raw, "sk_test_") || at(list.body, "data", 0, "id") != keyID {
		t.Fatalf("list = %s", list.raw)
	}
	if n := len(b.do(http.MethodGet, b.in("live", "/api_keys"), nil).body["data"].([]any)); n != 0 {
		t.Fatalf("a test key appears among %d live keys", n)
	}

	// It works against the API, for the project it was made in.
	asKey := &client{t: t, srv: c.srv, pool: c.pool, proj: project{key: apikey.Key{Plaintext: secret}}}
	asKey.do(http.MethodGet, "/v1/whoami", nil).want(t, http.StatusOK, "project_id", b.project, "mode", "test", "key_id", keyID)

	revoked := b.do(http.MethodPost, keys+"/"+keyID+"/revoke", nil)
	revoked.want(t, http.StatusOK, "id", keyID)
	if revoked.body["revoked_at"] == nil {
		t.Fatalf("revoke = %s", revoked.raw)
	}
	asKey.do(http.MethodGet, "/v1/whoami", nil).want(t, http.StatusUnauthorized, "error.code", "revoked_api_key")
	again := b.do(http.MethodPost, keys+"/"+keyID+"/revoke", nil)
	if again.body["revoked_at"] != revoked.body["revoked_at"] {
		t.Fatal("revoking twice changed the revocation time")
	}

	for range api.MaxActiveAPIKeys {
		b.do(http.MethodPost, keys, obj{"name": "k"}).want(t, http.StatusCreated)
	}
	b.do(http.MethodPost, keys, obj{"name": "one too many"}).want(t, http.StatusConflict, "error.code", "api_key_limit_reached")
}

// Signing in without proof of identity must not exist in production.
func TestDevSignInIsOffUnlessEnabled(t *testing.T) {
	c := newClient(t)
	q := store.New(c.pool)
	srv := httptest.NewServer(api.NewRouter(api.Deps{
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)), DB: c.pool, Keys: q, Idem: q,
		Sessions: session.New(c.pool, session.Options{}), Queries: q, Dashboard: api.DashboardOptions{Origin: dashboardOrigin},
	}))
	defer srv.Close()
	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/dashboard/session/dev", strings.NewReader(`{}`))
	req.Header.Set("Origin", dashboardOrigin)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close() //nolint:errcheck // test cleanup
	if res.StatusCode != http.StatusNotFound && res.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want the route not to exist", res.StatusCode)
	}
	if len(res.Cookies()) != 0 {
		t.Fatal("a cookie was set")
	}
}

func TestRenamingAProject(t *testing.T) {
	c := newClient(t)
	b, other := signIn(t, c), signIn(t, c)
	rename := func(who *browser, projectID string, body obj) reply {
		return who.do(http.MethodPost, "/projects/"+projectID+"/rename", body)
	}
	name := func(who *browser) string {
		return at(who.do(http.MethodGet, "/session", nil).body, "projects", 0, "name").(string)
	}

	rename(b, b.project, obj{"name": "  Acme   Stores "}).want(t, http.StatusOK, "object", "project", "id", b.project, "name", "Acme Stores")
	if got := name(b); got != "Acme Stores" {
		t.Fatalf("name = %q", got)
	}

	for _, bad := range []string{"", " ", strings.Repeat("a", 41), "acme.example", "Call 9876543210", "Acme\u202e"} {
		rename(b, b.project, obj{"name": bad}).want(t, http.StatusBadRequest, "error.code", "parameter_invalid", "error.param", "name")
	}
	rename(b, b.project, obj{"title": "Acme"}).want(t, http.StatusBadRequest)

	// Someone else's project is indistinguishable from one that is not there.
	rename(other, b.project, obj{"name": "Taken"}).want(t, http.StatusNotFound, "error.code", "project_not_found")
	rename(b, "proj_missing", obj{"name": "Acme"}).want(t, http.StatusNotFound, "error.code", "project_not_found")

	stranger := &browser{client: c, origin: dashboardOrigin}
	rename(stranger, b.project, obj{"name": "Taken"}).want(t, http.StatusUnauthorized, "error.code", "session_required")
	forged := *b
	forged.origin = "https://evil.example"
	rename(&forged, b.project, obj{"name": "Taken"}).want(t, http.StatusForbidden, "error.code", "origin_not_allowed")

	if got, theirs := name(b), name(other); got != "Acme Stores" || theirs == "Taken" {
		t.Fatalf("names = %q and %q", got, theirs)
	}
}
