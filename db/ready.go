package db

import (
	"context"
	"fmt"
	"io/fs"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Readiness says whether a process can serve: the database answers, and it
// has every migration this build was compiled with.
//
// The second half is what makes a deploy safe to get wrong. If new code
// starts before `twixt migrate` has run, it reports not ready, the load
// balancer keeps traffic on the old version, and nobody sees a query fail
// on a column that does not exist yet. A database that is ahead of the
// build is fine: that is an older version still running during a rollout,
// and migrations are written to keep it working.
type Readiness struct {
	pool *pgxpool.Pool
	want int64
}

// NewReadiness returns a check against pool.
func NewReadiness(pool *pgxpool.Pool) Readiness {
	return Readiness{pool: pool, want: latestMigration()}
}

// Ping returns nil when the process can serve.
func (r Readiness) Ping(ctx context.Context) error {
	var have int64
	// goose records each applied migration as a row; the table is missing
	// on a database that was never migrated, which is an error like any
	// other here.
	err := r.pool.QueryRow(ctx, "SELECT COALESCE(max(version_id), 0) FROM goose_db_version WHERE is_applied").Scan(&have)
	if err != nil {
		return fmt.Errorf("reading schema version: %w", err)
	}
	if have < r.want {
		return fmt.Errorf("database schema is at version %d and this build needs %d: run `twixt migrate`", have, r.want)
	}
	return nil
}

// latestMigration is the highest version among the embedded migrations.
func latestMigration() int64 {
	entries, err := fs.ReadDir(mustSub(), ".")
	if err != nil {
		panic(err) // the directory is embedded at compile time
	}
	var latest int64
	for _, e := range entries {
		prefix, _, _ := strings.Cut(e.Name(), "_")
		if v, err := strconv.ParseInt(prefix, 10, 64); err == nil && v > latest {
			latest = v
		}
	}
	return latest
}
