// Package db holds the SQL migrations, embedded so the binary can migrate
// its own database.
package db

import (
	"context"
	"database/sql"
	"embed"

	_ "github.com/jackc/pgx/v5/stdlib" // registers the "pgx" database/sql driver
	"github.com/pressly/goose/v3"
)

//go:embed migrations/*.sql
var migrations embed.FS

// migrationLockID identifies the advisory lock; any fixed number unique to
// this purpose will do.
const migrationLockID int64 = 7_489_316_520

// Migrate applies every pending migration to the database at url. It is
// safe to call from several processes at once.
func Migrate(ctx context.Context, url string) error {
	sqlDB, err := sql.Open("pgx", url)
	if err != nil {
		return err
	}
	defer sqlDB.Close() //nolint:errcheck // nothing useful to do if close fails after migrating

	// Hold a database-wide advisory lock while migrating. Several processes
	// start at once in production (and several test packages in CI); without
	// the lock they race to create the same tables. The lock belongs to this
	// one connection, and the call blocks until it is free.
	conn, err := sqlDB.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close() //nolint:errcheck // closing the connection releases the lock
	if _, err := conn.ExecContext(ctx, "SELECT pg_advisory_lock($1)", migrationLockID); err != nil {
		return err
	}

	provider, err := goose.NewProvider(goose.DialectPostgres, sqlDB, mustSub())
	if err != nil {
		return err
	}
	_, err = provider.Up(ctx)
	return err
}
