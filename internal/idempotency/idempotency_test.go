package idempotency_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jackedengineer/twixt/db"
	"github.com/jackedengineer/twixt/internal/apikey"
	"github.com/jackedengineer/twixt/internal/auth"
	"github.com/jackedengineer/twixt/internal/httpx"
	"github.com/jackedengineer/twixt/internal/id"
	"github.com/jackedengineer/twixt/internal/idempotency"
	"github.com/jackedengineer/twixt/internal/store"
)

// fixture wires the middleware in front of a handler the test controls,
// against a real Postgres, as an already-authenticated project.
type fixture struct {
	t       *testing.T
	pool    *pgxpool.Pool
	project string
	calls   atomic.Int64
	handler http.HandlerFunc
	srv     http.Handler
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	if err := db.Migrate(ctx, url); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)

	f := &fixture{t: t, pool: pool, project: newProject(t, pool)}
	// Default handler: echoes a fresh ID so a replay is distinguishable
	// from a second execution.
	f.handler = func(w http.ResponseWriter, _ *http.Request) {
		httpx.WriteJSON(w, http.StatusCreated, map[string]string{"id": id.New("msg")})
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	inner := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.calls.Add(1)
		f.handler(w, r)
	})
	f.srv = httpx.WithRequestID(idempotency.Middleware(store.New(pool), log)(inner))
	return f
}

func newProject(t *testing.T, pool *pgxpool.Pool) string {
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
	return proj.ID
}

type result struct {
	status   int
	body     string
	replayed bool
	code     string
}

func (f *fixture) do(method, project, key, body string) result {
	f.t.Helper()
	req := httptest.NewRequest(method, "/v1/things", strings.NewReader(body))
	if key != "" {
		req.Header.Set(idempotency.Header, key)
	}
	req = req.WithContext(auth.WithPrincipal(req.Context(), auth.Principal{ProjectID: project, Mode: apikey.Test}))
	rec := httptest.NewRecorder()
	f.srv.ServeHTTP(rec, req)

	var e struct{ Error struct{ Code string } }
	_ = json.Unmarshal(rec.Body.Bytes(), &e)
	return result{
		status:   rec.Code,
		body:     rec.Body.String(),
		replayed: rec.Header().Get(idempotency.ReplayedHeader) == "true",
		code:     e.Error.Code,
	}
}

func (f *fixture) post(key, body string) result { return f.do(http.MethodPost, f.project, key, body) }

func TestRetryReplaysTheOriginalResponse(t *testing.T) {
	f := newFixture(t)
	first := f.post("op-1", `{"to":"a"}`)
	second := f.post("op-1", `{"to":"a"}`)

	if first.status != http.StatusCreated || first.replayed {
		t.Fatalf("first = %+v", first)
	}
	if second.status != first.status || second.body != first.body || !second.replayed {
		t.Errorf("retry was not a replay:\n first  %+v\n second %+v", first, second)
	}
	if n := f.calls.Load(); n != 1 {
		t.Errorf("handler ran %d times, want 1", n)
	}
}

func TestSameKeyWithDifferentBodyIsRejected(t *testing.T) {
	f := newFixture(t)
	f.post("op-1", `{"to":"a"}`)
	got := f.post("op-1", `{"to":"b"}`)

	if got.status != http.StatusUnprocessableEntity || got.code != "idempotency_key_reused" {
		t.Errorf("got %+v, want 422 idempotency_key_reused", got)
	}
	if n := f.calls.Load(); n != 1 {
		t.Errorf("handler ran %d times, want 1", n)
	}
}

func TestConcurrentDuplicatesExecuteOnce(t *testing.T) {
	f := newFixture(t)
	release := make(chan struct{})
	f.handler = func(w http.ResponseWriter, _ *http.Request) {
		<-release // hold the first request open while the duplicates arrive
		httpx.WriteJSON(w, http.StatusCreated, map[string]string{"id": id.New("msg")})
	}

	const n = 12
	results := make([]result, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results[i] = f.post("storm", `{"to":"a"}`)
		}()
	}
	// Wait until one request is inside the handler, give the rest time to
	// collide with it, then let it finish.
	deadline := time.Now().Add(5 * time.Second)
	for f.calls.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(200 * time.Millisecond)
	close(release)
	wg.Wait()

	// A duplicate that arrived while the first was running is told so. One
	// that a busy machine delivered after the first had finished gets the
	// first's response instead: how many of each there are is a matter of
	// timing, and not what this test is about.
	var first, replays, inProgress int
	var body string
	for _, r := range results {
		switch {
		case r.status == http.StatusCreated && !r.replayed:
			first++
			body = r.body
		case r.status == http.StatusCreated:
			replays++
		case r.status == http.StatusConflict && r.code == "idempotency_request_in_progress":
			inProgress++
		default:
			t.Errorf("unexpected response %+v", r)
		}
	}
	if f.calls.Load() != 1 || first != 1 || replays+inProgress != n-1 {
		t.Errorf("calls=%d first=%d replays=%d in_progress=%d; want 1, 1, and %d between the last two",
			f.calls.Load(), first, replays, inProgress, n-1)
	}
	for _, r := range results {
		if r.replayed && r.body != body {
			t.Errorf("a replay answered %q, want the first response %q", r.body, body)
		}
	}

	// Once the first has finished, a retry gets its response.
	if again := f.post("storm", `{"to":"a"}`); !again.replayed || again.status != http.StatusCreated {
		t.Errorf("retry after completion = %+v, want a replay", again)
	}
}

func TestKeysAreScopedToTheProject(t *testing.T) {
	f := newFixture(t)
	other := newProject(t, f.pool)

	mine := f.post("shared-key", `{"to":"a"}`)
	theirs := f.do(http.MethodPost, other, "shared-key", `{"to":"a"}`)

	if theirs.replayed || theirs.body == mine.body {
		t.Error("one project received another project's stored response")
	}
	if n := f.calls.Load(); n != 2 {
		t.Errorf("handler ran %d times, want 2", n)
	}
}

// A refusal is not an outcome to remember: the caller fixes the cause and
// retries, with the same key or with a corrected body.
func TestClientErrorsReleaseTheKey(t *testing.T) {
	f := newFixture(t)
	f.handler = func(w http.ResponseWriter, r *http.Request) {
		httpx.WriteError(w, r, httpx.Error{Status: http.StatusPaymentRequired, Type: httpx.TypePayment, Code: "no_money", Message: "no"})
	}
	if got := f.post("op-1", `{}`); got.status != http.StatusPaymentRequired {
		t.Fatalf("first = %+v", got)
	}
	if got := f.post("op-1", `{}`); got.status != http.StatusPaymentRequired || got.replayed {
		t.Fatalf("second = %+v, want the request run again and refused again", got)
	}

	f.handler = func(w http.ResponseWriter, _ *http.Request) {
		httpx.WriteJSON(w, http.StatusCreated, map[string]string{"ok": "true"})
	}
	// A corrected body under the same key is a fresh request, not a reuse.
	if got := f.post("op-1", `{"fixed":true}`); got.status != http.StatusCreated || got.replayed {
		t.Errorf("retry after a 4xx = %+v, want a fresh 201", got)
	}
	if n := f.calls.Load(); n != 3 {
		t.Errorf("handler ran %d times, want 3", n)
	}
	// Once it has succeeded, the key is used up as before.
	if got := f.post("op-1", `{"fixed":true}`); got.status != http.StatusCreated || !got.replayed {
		t.Errorf("retry after success = %+v, want a replay", got)
	}
}

func TestServerErrorsReleaseTheKey(t *testing.T) {
	f := newFixture(t)
	f.handler = func(w http.ResponseWriter, r *http.Request) { httpx.WriteError(w, r, httpx.ErrInternal) }
	if got := f.post("op-1", `{}`); got.status != http.StatusInternalServerError {
		t.Fatalf("first = %+v", got)
	}

	f.handler = func(w http.ResponseWriter, _ *http.Request) {
		httpx.WriteJSON(w, http.StatusCreated, map[string]string{"ok": "true"})
	}
	got := f.post("op-1", `{}`)
	if got.status != http.StatusCreated || got.replayed {
		t.Errorf("retry after a 5xx = %+v, want a fresh 201", got)
	}
	if n := f.calls.Load(); n != 2 {
		t.Errorf("handler ran %d times, want 2", n)
	}
}

func TestPanicReleasesTheKey(t *testing.T) {
	f := newFixture(t)
	f.handler = func(http.ResponseWriter, *http.Request) { panic("boom") }
	func() {
		defer func() { _ = recover() }()
		f.post("op-1", `{}`)
	}()

	f.handler = func(w http.ResponseWriter, _ *http.Request) {
		httpx.WriteJSON(w, http.StatusCreated, map[string]string{"ok": "true"})
	}
	if got := f.post("op-1", `{}`); got.status != http.StatusCreated {
		t.Errorf("retry after a panic = %+v, want 201", got)
	}
}

func TestExpiredKeyIsForgotten(t *testing.T) {
	f := newFixture(t)
	first := f.post("op-1", `{}`)
	f.exec(`UPDATE idempotency_keys SET expires_at = now() - interval '1 second' WHERE project_id = $1`)

	second := f.post("op-1", `{}`)
	if second.replayed || second.body == first.body {
		t.Errorf("an expired key was replayed: %+v", second)
	}
}

func TestAbandonedClaimCanBeRetriedOnlyAfterItGoesStale(t *testing.T) {
	f := newFixture(t)
	// Simulate a process that claimed the key and died before answering.
	f.handler = func(http.ResponseWriter, *http.Request) {}
	f.post("op-1", `{"to":"a"}`)
	f.exec(`UPDATE idempotency_keys SET state = 'in_progress', response_status = NULL, response_body = NULL WHERE project_id = $1`)

	if got := f.post("op-1", `{"to":"a"}`); got.code != "idempotency_request_in_progress" {
		t.Fatalf("fresh in-progress claim = %+v, want 409", got)
	}

	f.exec(`UPDATE idempotency_keys SET locked_at = now() - interval '10 minutes' WHERE project_id = $1`)
	if got := f.post("op-1", `{"to":"b"}`); got.code != "idempotency_key_reused" {
		t.Errorf("stale claim with a different body = %+v, want 422", got)
	}
	f.handler = func(w http.ResponseWriter, _ *http.Request) {
		httpx.WriteJSON(w, http.StatusCreated, map[string]string{"ok": "true"})
	}
	if got := f.post("op-1", `{"to":"a"}`); got.status != http.StatusCreated || got.replayed {
		t.Errorf("stale claim with the same body = %+v, want a fresh 201", got)
	}
}

func TestRequestsWithoutAKeyAlwaysRun(t *testing.T) {
	f := newFixture(t)
	a, b := f.post("", `{}`), f.post("", `{}`)
	if a.body == b.body || f.calls.Load() != 2 {
		t.Error("requests without a key were deduplicated")
	}
	if got := f.do(http.MethodGet, f.project, "op-1", ""); got.replayed {
		t.Error("a GET was treated as idempotent-keyed")
	}
}

func TestInvalidKeysAreRejected(t *testing.T) {
	f := newFixture(t)
	for name, key := range map[string]string{
		"too long":   strings.Repeat("k", 256),
		"has space":  "two words",
		"non-ascii":  "clé",
		"whitespace": " ",
	} {
		if got := f.post(key, `{}`); got.status != http.StatusBadRequest || got.code != "invalid_idempotency_key" {
			t.Errorf("%s: got %+v, want 400 invalid_idempotency_key", name, got)
		}
	}
	if n := f.calls.Load(); n != 0 {
		t.Errorf("handler ran %d times for invalid keys", n)
	}
	if got := f.post(strings.Repeat("k", 255), `{}`); got.status != http.StatusCreated {
		t.Errorf("255-character key = %+v, want 201", got)
	}
}

func (f *fixture) exec(sql string) {
	f.t.Helper()
	if _, err := f.pool.Exec(context.Background(), sql, f.project); err != nil {
		f.t.Fatal(fmt.Errorf("exec: %w", err))
	}
}
