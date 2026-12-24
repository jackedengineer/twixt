package api_test

import (
	"context"
	"net/http"
	"strconv"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jackedengineer/twixt/internal/api"
	"github.com/jackedengineer/twixt/internal/apikey"
	"github.com/jackedengineer/twixt/internal/id"
	"github.com/jackedengineer/twixt/internal/ratelimit"
	"github.com/jackedengineer/twixt/internal/store"
)

// newKey adds a key to an existing project.
func newKey(t *testing.T, pool *pgxpool.Pool, projectID string, mode apikey.Mode) (apikey.Key, string) {
	t.Helper()
	key, err := apikey.Generate(mode)
	if err != nil {
		t.Fatal(err)
	}
	row, err := store.New(pool).CreateAPIKey(context.Background(), store.CreateAPIKeyParams{
		ID: id.New("key"), ProjectID: projectID, Name: "test", Mode: string(mode), KeyHash: key.Hash, LastFour: key.LastFour,
	})
	if err != nil {
		t.Fatal(err)
	}
	return key, row.ID
}

// newClientOn is the same project on a new server, as after a restart.
func newClientOn(t *testing.T, c *client) *client {
	t.Helper()
	srv, pool := setup(t)
	return &client{t: t, srv: srv, pool: pool, proj: c.proj}
}

func (c *client) rows(query string, args ...any) int {
	c.t.Helper()
	var n int
	if err := c.pool.QueryRow(context.Background(), query, args...).Scan(&n); err != nil {
		c.t.Fatal(err)
	}
	return n
}

// slow is a bucket that does not refill during a test.
func slow(burst int) *ratelimit.Limiter {
	return ratelimit.New(ratelimit.Limit{Rate: 0.001, Burst: burst})
}

func (r reply) wantTooFast(t *testing.T) {
	t.Helper()
	r.want(t, http.StatusTooManyRequests, "error.type", "rate_limit_error", "error.code", "rate_limit_exceeded")
	if n, err := strconv.Atoi(r.header.Get("Retry-After")); err != nil || n < 1 {
		t.Fatalf("Retry-After = %q, want whole seconds", r.header.Get("Retry-After"))
	}
}

func TestAProjectIsLimitedAndToldWhereItStands(t *testing.T) {
	withLimits(t, api.Limits{API: slow(3)})
	c := newClient(t)

	for left := 2; left >= 0; left-- {
		r := c.do(http.MethodGet, "/v1/whoami", nil)
		r.want(t, http.StatusOK)
		if r.header.Get("RateLimit-Limit") != "3" || r.header.Get("RateLimit-Remaining") != strconv.Itoa(left) || r.header.Get("RateLimit-Reset") == "" {
			t.Fatalf("with %d left, headers are %v", left, r.header)
		}
	}
	over := c.do(http.MethodGet, "/v1/whoami", nil)
	over.wantTooFast(t)
	if over.header.Get("RateLimit-Remaining") != "0" {
		t.Fatalf("RateLimit-Remaining = %q when refused", over.header.Get("RateLimit-Remaining"))
	}

	// The limit is the project's in one mode. Its live mode and other
	// projects have their own.
	c.another(apikey.Test).do(http.MethodGet, "/v1/whoami", nil).want(t, http.StatusOK)
	live := &client{t: t, srv: c.srv, pool: c.pool, proj: c.proj}
	live.proj.key, live.proj.keyID = newKey(t, c.pool, c.proj.id, apikey.Live)
	live.do(http.MethodGet, "/v1/whoami", nil).want(t, http.StatusOK, "mode", "live")

	// A second key for the same project and mode shares the limit.
	second := &client{t: t, srv: c.srv, pool: c.pool, proj: c.proj}
	second.proj.key, second.proj.keyID = newKey(t, c.pool, c.proj.id, apikey.Test)
	second.do(http.MethodGet, "/v1/whoami", nil).wantTooFast(t)
}

func TestARefusedRequestDoesNotUseUpItsIdempotencyKey(t *testing.T) {
	withLimits(t, api.Limits{API: slow(1)})
	c := newClient(t)
	c.do(http.MethodGet, "/v1/whoami", nil).want(t, http.StatusOK)

	key := id.New("idem")
	body := obj{"to": obj{"phone_number": "+919876543210"}}
	c.do(http.MethodPost, "/v1/verifications", body, "Idempotency-Key", key).wantTooFast(t)
	if n := c.rows("SELECT count(*) FROM verifications WHERE project_id = $1", c.proj.id); n != 0 {
		t.Fatalf("a refused request stored %d verifications", n)
	}

	// Later, the same key runs the request for the first time.
	withLimits(t, api.Limits{})
	again := newClientOn(t, c)
	first := again.do(http.MethodPost, "/v1/verifications", body, "Idempotency-Key", key)
	first.want(t, http.StatusCreated)
	if first.header.Get("Idempotent-Replayed") != "" {
		t.Fatal("the refusal was stored and replayed")
	}
}

func TestBadKeysAreLimitedByAddressAndGoodKeysAreNot(t *testing.T) {
	withLimits(t, api.Limits{BadKeys: slow(2)})
	c := newClient(t)
	bad := func() reply { return c.do(http.MethodGet, "/v1/whoami", nil, "Authorization", "Bearer sk_test_wrong") }

	// Good requests never count, however many.
	for range 5 {
		c.do(http.MethodGet, "/v1/whoami", nil).want(t, http.StatusOK)
	}
	bad().want(t, http.StatusUnauthorized)
	bad().want(t, http.StatusUnauthorized)
	bad().wantTooFast(t)
	c.do(http.MethodGet, "/v1/whoami", nil, "Authorization", "").wantTooFast(t)
	// The key that has been working keeps working: a bad neighbour behind
	// the same address must not stop a healthy server.
	c.do(http.MethodGet, "/v1/whoami", nil).want(t, http.StatusOK)
	// A key this server has not just seen is refused without being looked
	// at, good or not.
	c.another(apikey.Test).do(http.MethodGet, "/v1/whoami", nil).wantTooFast(t)
	// Revoking the working key still takes effect at once.
	c.exec("UPDATE api_keys SET revoked_at = now() WHERE id = $1", c.proj.keyID)
	c.do(http.MethodGet, "/v1/whoami", nil).want(t, http.StatusUnauthorized, "error.code", "revoked_api_key")
}

func TestSignInIsLimitedByAddress(t *testing.T) {
	withLimits(t, api.Limits{SignIn: slow(2)})
	c := newClient(t)
	signIn := func() reply {
		return c.do(http.MethodPost, "/dashboard/session/dev", obj{"email": id.New("user") + "@example.com"}, "Origin", dashboardOrigin)
	}
	signIn().want(t, http.StatusCreated)
	signIn().want(t, http.StatusCreated)
	signIn().wantTooFast(t)
	// Listing the providers is not a sign-in attempt.
	c.do(http.MethodGet, "/dashboard/auth/providers", nil).want(t, http.StatusOK)
}

func TestADashboardUserIsLimited(t *testing.T) {
	withLimits(t, api.Limits{Dashboard: slow(2)})
	b := signIn(t, newClient(t))
	b.do(http.MethodGet, "/session", nil).want(t, http.StatusOK)
	b.do(http.MethodGet, "/session", nil).want(t, http.StatusOK)
	b.do(http.MethodGet, "/session", nil).wantTooFast(t)
	// Another user is unaffected.
	signIn(t, b.client).do(http.MethodGet, "/session", nil).want(t, http.StatusOK)
}
