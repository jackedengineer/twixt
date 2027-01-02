package tidy_test

import (
	"context"
	"crypto/sha256"
	"os"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jackedengineer/twixt/db"
	"github.com/jackedengineer/twixt/internal/id"
	"github.com/jackedengineer/twixt/internal/store"
	"github.com/jackedengineer/twixt/internal/tidy"
)

func connect(t *testing.T) *pgxpool.Pool {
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
	return pool
}

func exec(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	if _, err := pool.Exec(context.Background(), sql, args...); err != nil {
		t.Fatal(err)
	}
}

func count(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// The test database is shared and keeps what earlier runs left, so the
// test looks only at the rows it made, and cannot say how many rounds the
// rest will take.
func TestExpiredRowsGoABatchAtATimeAndTheRestStay(t *testing.T) {
	pool := connect(t)
	ctx := context.Background()
	q := store.New(pool)

	org, err := q.CreateOrganization(ctx, store.CreateOrganizationParams{ID: id.New("org"), Name: "Tidy"})
	if err != nil {
		t.Fatal(err)
	}
	proj, err := q.CreateProject(ctx, store.CreateProjectParams{ID: id.New("proj"), OrganizationID: org.ID, Name: "Tidy"})
	if err != nil {
		t.Fatal(err)
	}
	user, err := q.UpsertUser(ctx, store.UpsertUserParams{ID: id.New("usr"), Email: id.New("tidy") + "@example.com", Name: "Tidy"})
	if err != nil {
		t.Fatal(err)
	}

	hash := sha256.Sum256([]byte("request"))
	key := func(name, expires string) {
		exec(t, pool, `INSERT INTO idempotency_keys (project_id, mode, key, request_hash, state, response_status, response_body, expires_at)
			VALUES ($1, 'test', $2, $3, 'completed', 201, '{}', now() + $4::interval)`, proj.ID, name, hash[:], expires)
	}
	for _, name := range []string{"spent-1", "spent-2", "spent-3", "spent-4", "spent-5"} {
		key(name, "-1 hour")
	}
	key("remembered", "1 hour")
	session := func(expires string) string {
		sid, token := id.New("ses"), sha256.Sum256([]byte(id.New("token")))
		exec(t, pool, `INSERT INTO sessions (id, token_hash, user_id, expires_at) VALUES ($1, $2, $3, now() + $4::interval)`,
			sid, token[:], user.ID, expires)
		return sid
	}
	over, current := session("-1 hour"), session("1 hour")

	tidier := tidy.New(pool, 2)
	n, err := tidier.RunOnce(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if n < 1 || n > 4 {
		t.Fatalf("one round deleted %d rows, want between 1 and 4: two of each kind at most", n)
	}
	for rounds := 0; n > 0; rounds++ {
		if rounds > 100000 {
			t.Fatal("expired rows never ran out")
		}
		if n, err = tidier.RunOnce(ctx); err != nil {
			t.Fatal(err)
		}
	}

	if got := count(t, pool, `SELECT count(*) FROM idempotency_keys WHERE project_id = $1 AND key LIKE 'spent-%'`, proj.ID); got != 0 {
		t.Errorf("%d expired idempotency keys are left, want none", got)
	}
	if got := count(t, pool, `SELECT count(*) FROM idempotency_keys WHERE project_id = $1 AND key = 'remembered'`, proj.ID); got != 1 {
		t.Errorf("the key that has not expired: found %d, want 1", got)
	}
	if got := count(t, pool, `SELECT count(*) FROM sessions WHERE id = $1`, over); got != 0 {
		t.Errorf("the expired sign-in is still there")
	}
	if got := count(t, pool, `SELECT count(*) FROM sessions WHERE id = $1`, current); got != 1 {
		t.Errorf("the sign-in that has not expired: found %d, want 1", got)
	}
}
