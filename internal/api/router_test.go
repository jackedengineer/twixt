package api_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jackedengineer/twixt/db"
	"github.com/jackedengineer/twixt/internal/api"
	"github.com/jackedengineer/twixt/internal/apikey"
	"github.com/jackedengineer/twixt/internal/domain"
	"github.com/jackedengineer/twixt/internal/email"
	"github.com/jackedengineer/twixt/internal/id"
	"github.com/jackedengineer/twixt/internal/operator"
	"github.com/jackedengineer/twixt/internal/payment"
	"github.com/jackedengineer/twixt/internal/razorpay"
	"github.com/jackedengineer/twixt/internal/session"
	"github.com/jackedengineer/twixt/internal/store"
	"github.com/jackedengineer/twixt/internal/verify"
	"github.com/jackedengineer/twixt/internal/webhook"
)

// These tests run against a real Postgres so that the SQL, the constraints
// and the handlers are exercised together. Set TEST_DATABASE_URL (the
// Makefile does) or they are skipped.
func setup(t *testing.T) (*httptest.Server, *pgxpool.Pool) {
	t.Helper()
	return setupDashboard(t, api.DashboardOptions{Origin: dashboardOrigin, DevSignIn: true, InsecureCookies: true})
}

// setupDashboard starts the API with the given dashboard options.
func setupDashboard(t *testing.T, opts api.DashboardOptions) (*httptest.Server, *pgxpool.Pool) {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	if err := db.Migrate(ctx, url); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	pool, err := db.Connect(ctx, url)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(pool.Close)

	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	q := store.New(pool)
	srv := httptest.NewServer(api.NewRouter(api.Deps{Version: "test-build", Log: log, DB: db.NewReadiness(pool), Keys: q, Idem: q, Verify: verify.New(pool, verifyOptions), Email: email.New(pool, emailOptions), Domains: domain.New(pool, domain.Options{Provider: registrar, Reserved: []string{"twixt.test"}}), Webhooks: webhook.New(pool, local),
		Sessions: session.New(pool, session.Options{}), Queries: q, Dashboard: opts, Limits: limits,
		Operator: operator.New(pool, operator.Options{Emails: []string{operatorEmail}, SignupCreditSlots: 10}),
		Payments: payment.New(pool, payments, log), PaymentWebhookSecret: paymentWebhookSecret}))
	t.Cleanup(srv.Close)
	return srv, pool
}

// operatorEmail is the one address the test servers let use the admin routes.
const operatorEmail = "operator@example.com"

const dashboardOrigin = "https://app.twixt.test"

// payments is the payment provider of the next test server. Without one,
// adding money is switched off; withRazorpay sets a stand-in.
var payments *razorpay.Client

const paymentWebhookSecret = "a-webhook-secret-for-tests"

// limits are the rate limits of the next test server. Most tests run
// without any; a test that wants them calls withLimits first.
var limits api.Limits

func withLimits(t *testing.T, l api.Limits) {
	t.Helper()
	limits = l
	t.Cleanup(func() { limits = api.Limits{} })
}

// emailOptions switches live email on for the test server, at 0.05 rupees a
// recipient.
var emailOptions = email.Options{Live: true, PriceMicros: 50_000}

// verifyOptions switches live verifications on, at 0.04 rupees a code.
var verifyOptions = verify.Options{Live: true, EmailPriceMicros: 40_000, CodeSecret: []byte("a-test-secret-that-is-long-enough-000")}

type project struct {
	id, orgID string
	key       apikey.Key
	keyID     string
}

func newProject(t *testing.T, pool *pgxpool.Pool, mode apikey.Mode) project {
	t.Helper()
	ctx := context.Background()
	q := store.New(pool)
	org, err := q.CreateOrganization(ctx, store.CreateOrganizationParams{ID: id.New("org"), Name: "Test org"})
	if err != nil {
		t.Fatal(err)
	}
	proj, err := q.CreateProject(ctx, store.CreateProjectParams{ID: id.New("proj"), OrganizationID: org.ID, Name: "Test project"})
	if err != nil {
		t.Fatal(err)
	}
	key, err := apikey.Generate(mode)
	if err != nil {
		t.Fatal(err)
	}
	row, err := q.CreateAPIKey(ctx, store.CreateAPIKeyParams{
		ID: id.New("key"), ProjectID: proj.ID, Name: "test", Mode: string(mode), KeyHash: key.Hash, LastFour: key.LastFour,
	})
	if err != nil {
		t.Fatal(err)
	}
	return project{id: proj.ID, orgID: org.ID, key: key, keyID: row.ID}
}

type errorBody struct {
	Error struct {
		Type, Code, Message, Suggestion string
		DocURL                          string `json:"doc_url"`
		RequestID                       string `json:"request_id"`
	}
}

func get(t *testing.T, url, authorization string) (*http.Response, []byte) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodGet, url, nil)
	if authorization != "" {
		req.Header.Set("Authorization", authorization)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close() //nolint:errcheck // test cleanup
	body, _ := io.ReadAll(res.Body)
	return res, body
}

func TestHealthAndReadiness(t *testing.T) {
	srv, _ := setup(t)
	for _, path := range []string{"/healthz", "/readyz"} {
		res, _ := get(t, srv.URL+path, "")
		if res.StatusCode != http.StatusOK {
			t.Errorf("%s = %d, want 200", path, res.StatusCode)
		}
	}
	// A deploy is confirmed from outside by asking which build answers.
	if _, body := get(t, srv.URL+"/healthz", ""); !strings.Contains(string(body), `"version":"test-build"`) {
		t.Errorf("/healthz = %s, want the build's version", body)
	}
}

func TestWhoamiReturnsTheCallersOwnProject(t *testing.T) {
	srv, pool := setup(t)
	mine := newProject(t, pool, apikey.Test)
	other := newProject(t, pool, apikey.Live)

	res, body := get(t, srv.URL+"/v1/whoami", "Bearer "+mine.key.Plaintext)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, body = %s", res.StatusCode, body)
	}
	var got struct {
		ProjectID      string `json:"project_id"`
		OrganizationID string `json:"organization_id"`
		KeyID          string `json:"key_id"`
		Mode           string
	}
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatal(err)
	}
	if got.ProjectID != mine.id || got.OrganizationID != mine.orgID || got.KeyID != mine.keyID || got.Mode != "test" {
		t.Errorf("whoami = %+v, want project %s in test mode", got, mine.id)
	}
	if got.ProjectID == other.id {
		t.Error("whoami returned another tenant's project")
	}
	if strings.Contains(string(body), mine.key.Plaintext) {
		t.Error("response echoed the secret key")
	}
}

func TestAnExampleRunAsWrittenIsToldTheKeyIsAPlaceholder(t *testing.T) {
	srv, pool := setup(t)
	p := newProject(t, pool, apikey.Test)

	for _, key := range []string{"sk_live_...", "sk_test_...", "sk_live_…"} {
		res, body := get(t, srv.URL+"/v1/whoami", "Bearer "+key)
		var e errorBody
		if err := json.Unmarshal(body, &e); err != nil {
			t.Fatalf("%s: body is not the error shape: %s", key, body)
		}
		if res.StatusCode != http.StatusUnauthorized || e.Error.Code != "invalid_api_key" {
			t.Errorf("%s: status = %d, code = %q, want 401 invalid_api_key", key, res.StatusCode, e.Error.Code)
		}
		if !strings.Contains(e.Error.Message, "placeholder") || !strings.Contains(e.Error.Suggestion, "your own key") {
			t.Errorf("%s: the error does not say the key is a placeholder: %+v", key, e.Error)
		}
	}

	// A real key that is merely wrong keeps the general advice.
	_, body := get(t, srv.URL+"/v1/whoami", "Bearer "+strings.Replace(p.key.Plaintext, "sk_test_", "sk_live_", 1))
	if strings.Contains(string(body), "placeholder") {
		t.Errorf("a mistyped key was called a placeholder: %s", body)
	}
}

func TestAuthenticationFailures(t *testing.T) {
	srv, pool := setup(t)
	p := newProject(t, pool, apikey.Test)
	unknown, _ := apikey.Generate(apikey.Test)

	revoked := newProject(t, pool, apikey.Test)
	if n, err := store.New(pool).RevokeAPIKey(context.Background(), store.RevokeAPIKeyParams{ID: revoked.keyID, ProjectID: revoked.id}); err != nil || n != 1 {
		t.Fatalf("revoke: n=%d err=%v", n, err)
	}

	cases := []struct {
		name, authorization, wantCode string
	}{
		{"no header", "", "missing_api_key"},
		{"wrong scheme", "Basic " + p.key.Plaintext, "missing_api_key"},
		{"empty bearer", "Bearer ", "missing_api_key"},
		{"malformed key", "Bearer not-a-key", "invalid_api_key"},
		{"well-formed but unknown key", "Bearer " + unknown.Plaintext, "invalid_api_key"},
		{"test key presented as live", "Bearer " + strings.Replace(p.key.Plaintext, "sk_test_", "sk_live_", 1), "invalid_api_key"},
		{"revoked key", "Bearer " + revoked.key.Plaintext, "revoked_api_key"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res, body := get(t, srv.URL+"/v1/whoami", tc.authorization)
			if res.StatusCode != http.StatusUnauthorized {
				t.Fatalf("status = %d, want 401; body = %s", res.StatusCode, body)
			}
			var e errorBody
			if err := json.Unmarshal(body, &e); err != nil {
				t.Fatalf("body is not the error shape: %s", body)
			}
			if e.Error.Code != tc.wantCode {
				t.Errorf("code = %q, want %q", e.Error.Code, tc.wantCode)
			}
			if e.Error.Type != "authentication_error" || e.Error.Suggestion == "" ||
				!strings.HasSuffix(e.Error.DocURL, "/"+tc.wantCode) {
				t.Errorf("incomplete error body: %+v", e.Error)
			}
			if e.Error.RequestID == "" || e.Error.RequestID != res.Header.Get("Twixt-Request-Id") {
				t.Errorf("request_id %q does not match header %q", e.Error.RequestID, res.Header.Get("Twixt-Request-Id"))
			}
		})
	}
}

func TestUnknownRoutesUseTheErrorShape(t *testing.T) {
	srv, _ := setup(t)

	res, body := get(t, srv.URL+"/nope", "")
	var e errorBody
	if res.StatusCode != http.StatusNotFound || json.Unmarshal(body, &e) != nil || e.Error.Code != "route_not_found" {
		t.Errorf("GET /nope = %d %s", res.StatusCode, body)
	}

	req, _ := http.NewRequest(http.MethodDelete, srv.URL+"/healthz", nil)
	res2, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res2.Body.Close() //nolint:errcheck // test cleanup
	if res2.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("DELETE /healthz = %d, want 405", res2.StatusCode)
	}
}

func TestSecurityHeaders(t *testing.T) {
	srv, _ := setup(t)
	res, _ := get(t, srv.URL+"/healthz", "")
	for header, want := range map[string]string{
		"X-Content-Type-Options": "nosniff",
		"Cache-Control":          "no-store",
	} {
		if got := res.Header.Get(header); got != want {
			t.Errorf("%s = %q, want %q", header, got, want)
		}
	}
	if res.Header.Get("Strict-Transport-Security") == "" || res.Header.Get("Twixt-Request-Id") == "" {
		t.Error("missing HSTS or request ID header")
	}
}

func TestLastUsedIsRecorded(t *testing.T) {
	srv, pool := setup(t)
	p := newProject(t, pool, apikey.Test)
	get(t, srv.URL+"/v1/whoami", "Bearer "+p.key.Plaintext)

	var used bool
	if err := pool.QueryRow(context.Background(),
		"SELECT last_used_at IS NOT NULL FROM api_keys WHERE id = $1", p.keyID).Scan(&used); err != nil {
		t.Fatal(err)
	}
	if !used {
		t.Error("last_used_at was not set after an authenticated request")
	}
}
