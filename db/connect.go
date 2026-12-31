package db

import (
	"context"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

// maxConns is how many connections one process keeps unless the URL sets
// pool_max_conns. The driver's own default is four on a small server,
// which a handful of requests waiting on a lock use up, and which the
// worker's jobs, each with a loop of its own, would queue behind. Two API
// processes and a worker at this size use under a third of what Postgres
// allows by default.
const maxConns = 10

// Connect opens a connection pool whose timestamps are read as UTC.
//
// A timestamptz is an instant with no zone of its own, and the driver hands
// it back in the server process's local zone. The API prints timestamps as
// it receives them, so without this the same instant would be written as
// "...+05:30" by a server in India and "...Z" by one elsewhere. Every
// timestamp the API returns ends in Z; this is where that is decided.
func Connect(ctx context.Context, url string) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, err
	}
	if !strings.Contains(url, "pool_max_conns") {
		cfg.MaxConns = maxConns
	}
	cfg.AfterConnect = func(_ context.Context, conn *pgx.Conn) error {
		conn.TypeMap().RegisterType(&pgtype.Type{
			Name: "timestamptz", OID: pgtype.TimestamptzOID,
			Codec: &pgtype.TimestamptzCodec{ScanLocation: time.UTC},
		})
		return nil
	}
	return pgxpool.NewWithConfig(ctx, cfg)
}
