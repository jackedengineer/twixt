// Package tidy deletes what nothing will read again: idempotency keys
// whose day has passed, and sign-ins that have expired. A table that only
// grows takes the disk with it, and every backup copies it whole.
package tidy

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jackedengineer/twixt/internal/store"
)

// Batch is how many rows of each kind one round deletes: few enough that a
// round is over in well under a second, whatever has piled up.
const Batch = 2000

// Tidier deletes expired rows.
type Tidier struct {
	pool  *pgxpool.Pool
	batch int32
}

// New returns a Tidier that deletes batch rows of each kind in a round.
func New(pool *pgxpool.Pool, batch int32) *Tidier {
	return &Tidier{pool: pool, batch: batch}
}

// RunOnce deletes one batch of each kind and reports how many rows went.
// The worker comes straight back while that is not zero, so a backlog is
// worked off a batch at a time. Any number of workers may run it at once:
// each skips the rows another is deleting.
func (t *Tidier) RunOnce(ctx context.Context) (int, error) {
	q := store.New(t.pool)
	keys, err := q.DeleteExpiredIdempotencyKeys(ctx, t.batch)
	if err != nil {
		return 0, fmt.Errorf("tidy: idempotency keys: %w", err)
	}
	sessions, err := q.DeleteExpiredSessions(ctx, t.batch)
	if err != nil {
		return int(keys), fmt.Errorf("tidy: sessions: %w", err)
	}
	return int(keys + sessions), nil
}
