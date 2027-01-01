package db_test

import (
	"context"
	"errors"
	"math/rand/v2"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jackedengineer/twixt/db"
)

// connect opens a pool on the test database, with settings added to its URL.
func connect(t *testing.T, settings string) *pgxpool.Pool {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	if settings != "" {
		sep := "?"
		if strings.Contains(url, "?") {
			sep = "&"
		}
		url += sep + settings
	}
	pool, err := db.Connect(context.Background(), url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func show(t *testing.T, pool *pgxpool.Pool, setting string) string {
	t.Helper()
	var value string
	if err := pool.QueryRow(context.Background(), "SELECT current_setting($1)", setting).Scan(&value); err != nil {
		t.Fatal(err)
	}
	return value
}

func sqlState(err error) string {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code
	}
	return ""
}

func TestEveryConnectionLimitsHowLongItWaits(t *testing.T) {
	pool := connect(t, "")
	for setting, want := range map[string]string{
		"statement_timeout": "10s", "lock_timeout": "3s", "idle_in_transaction_session_timeout": "1min",
	} {
		if got := show(t, pool, setting); got != want {
			t.Errorf("%s = %s, want %s", setting, got, want)
		}
	}
}

// Whoever runs Twixt can choose other limits in the URL, and a query that
// outlasts its limit is stopped and gives its connection back.
func TestAQueryThatRunsTooLongIsStopped(t *testing.T) {
	pool := connect(t, "statement_timeout=250ms&pool_max_conns=1")
	if got := show(t, pool, "lock_timeout"); got != "3s" {
		t.Errorf("lock_timeout = %s, want 3s: setting one limit must leave the others", got)
	}
	ctx := context.Background()
	start := time.Now()
	_, err := pool.Exec(ctx, "SELECT pg_sleep(30)")
	if sqlState(err) != "57014" || time.Since(start) > 5*time.Second {
		t.Fatalf("a 30 second query ended after %s with %v, want it cancelled at once", time.Since(start), err)
	}
	var one int
	if err := pool.QueryRow(ctx, "SELECT 1").Scan(&one); err != nil {
		t.Fatalf("the pool's one connection was not usable afterwards: %v", err)
	}
}

// Requests queued behind a lock that nobody lets go of must not keep every
// connection: each gives up, and the next request gets through.
func TestWaitingOnALockGivesUpAndFreesTheConnection(t *testing.T) {
	pool := connect(t, "pool_max_conns=2")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	holder, err := pgx.Connect(ctx, os.Getenv("TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	defer holder.Close(context.Background()) //nolint:errcheck // closing lets go of the lock
	key := rand.Int64()
	if _, err := holder.Exec(ctx, "SELECT pg_advisory_lock($1)", key); err != nil {
		t.Fatal(err)
	}

	waiting := make(chan error, 2)
	for range 2 {
		go func() {
			_, err := pool.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", key)
			waiting <- err
		}()
	}
	// Both of the pool's connections are now waiting.
	for n := 0; n < 2; time.Sleep(10 * time.Millisecond) {
		if err := holder.QueryRow(ctx, "SELECT count(*) FROM pg_locks WHERE locktype = 'advisory' AND NOT granted").Scan(&n); err != nil {
			t.Fatal(err)
		}
	}
	var one int
	if err := pool.QueryRow(ctx, "SELECT 1").Scan(&one); err != nil {
		t.Fatalf("a third query never got a connection: %v", err)
	}
	for range 2 {
		if err := <-waiting; sqlState(err) != "55P03" {
			t.Fatalf("a query waiting on a lock ended with %v, want it to give up waiting", err)
		}
	}
}
