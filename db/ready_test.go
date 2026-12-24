package db_test

import (
	"context"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/jackedengineer/twixt/db"
	"github.com/jackedengineer/twixt/internal/id"
)

// newDatabase creates an empty database for one test and returns its URL.
func newDatabase(t *testing.T) string {
	t.Helper()
	base := os.Getenv("TEST_DATABASE_URL")
	if base == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	admin, err := pgx.Connect(ctx, base)
	if err != nil {
		t.Fatal(err)
	}
	name := "twixt_ready_" + strings.TrimPrefix(id.New("t"), "t_")
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{name}.Sanitize()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = admin.Exec(ctx, "DROP DATABASE IF EXISTS "+pgx.Identifier{name}.Sanitize()+" WITH (FORCE)")
		_ = admin.Close(ctx)
	})
	u, err := url.Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + name
	return u.String()
}

// New code must not take traffic until the database has the schema it was
// built for; a database that is ahead is an older build mid-rollout and
// must keep serving.
func TestReadinessFollowsTheSchema(t *testing.T) {
	ctx := context.Background()
	u := newDatabase(t)
	pool, err := db.Connect(ctx, u)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	ready := db.NewReadiness(pool)

	if err := ready.Ping(ctx); err == nil {
		t.Fatal("ready on a database that was never migrated")
	}
	if err := db.Migrate(ctx, u); err != nil {
		t.Fatal(err)
	}
	if err := ready.Ping(ctx); err != nil {
		t.Fatalf("not ready after migrating: %v", err)
	}

	// One migration short: the state of a deploy that started the new
	// build first.
	if _, err := pool.Exec(ctx, "DELETE FROM goose_db_version WHERE version_id = (SELECT max(version_id) FROM goose_db_version)"); err != nil {
		t.Fatal(err)
	}
	err = ready.Ping(ctx)
	if err == nil || !strings.Contains(err.Error(), "twixt migrate") {
		t.Fatalf("with a migration missing: %v, want an error that says to migrate", err)
	}

	// Ahead of the build: a newer release has migrated already.
	if _, err := pool.Exec(ctx, "INSERT INTO goose_db_version (version_id, is_applied) VALUES (99999, true)"); err != nil {
		t.Fatal(err)
	}
	if err := ready.Ping(ctx); err != nil {
		t.Fatalf("not ready on a database ahead of the build: %v", err)
	}
}
