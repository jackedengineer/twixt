package api_test

import (
	"context"
	"net/http"
	"testing"
	"time"
)

// A request that cannot get a lock it needs must not wait for good, holding
// a database connection everybody shares. It gives up after a few seconds,
// says so, applies nothing, and works when it is sent again.
func TestARequestStuckBehindALockFailsCleanlyAndCanBeRetried(t *testing.T) {
	c := liveClient(t, 1)
	other := liveClient(t, 1)
	ctx := context.Background()
	stuck, err := c.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer stuck.Rollback(ctx) //nolint:errcheck // no-op once rolled back below
	if _, err := stuck.Exec(ctx, "SELECT 1 FROM projects WHERE id = $1 FOR UPDATE", c.proj.id); err != nil {
		t.Fatal(err)
	}

	start := time.Now()
	answered := make(chan reply, 1)
	go func() { answered <- c.create(emailTo(someone())) }()
	// Nobody else waits with it.
	other.create(emailTo(someone())).want(t, http.StatusCreated)
	if waited := time.Since(start); waited > 2*time.Second {
		t.Fatalf("another project's request took %s while one was stuck", waited)
	}
	r := <-answered
	r.want(t, http.StatusInternalServerError, "error.code", "internal_error")
	if waited := time.Since(start); waited > 8*time.Second {
		t.Fatalf("the stuck request was answered after %s", waited)
	}

	if err := stuck.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	c.wantBalance("1.00", "0.00", "0.00")
	c.create(emailTo(someone())).want(t, http.StatusCreated)
	c.wantBalance("0.96", "0.04", "0.04")
}
