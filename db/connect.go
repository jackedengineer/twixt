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

// limits are how long a connection may wait, unless the URL sets its own.
// With none, a query stuck behind a lock or on a slow plan keeps its
// connection for as long as it takes, and a handful of them take the whole
// pool: the API then answers nobody, including customers whose requests
// have nothing to do with the stuck ones. Stopped, the query fails, its
// transaction rolls back and the request is answered with a 5xx that is
// safe to retry.
//
// They are set on the connections this pool opens and nowhere else, so
// migrations, backups and a person at a prompt are not held to them.
var limits = map[string]string{
	// Longer than any query here should take, and well inside the time the
	// API allows itself to answer.
	"statement_timeout": "10s",
	// Locks here are held for milliseconds. Waiting this long for one means
	// its holder is stuck, and waiting longer would not help.
	"lock_timeout": "3s",
	// A transaction left open keeps its locks. The longest anything pauses
	// inside one is a call to the mail provider while a domain is added.
	"idle_in_transaction_session_timeout": "60s",
}

// connectTimeout is how long opening one connection may take. The database
// is a few milliseconds away; one that has not answered by now is down.
const connectTimeout = 5 * time.Second

// Connect opens a connection pool whose timestamps are read as UTC, and
// whose connections give up when they are kept waiting: see limits.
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
	if !strings.Contains(url, "connect_timeout") {
		cfg.ConnConfig.ConnectTimeout = connectTimeout
	}
	for setting, value := range limits {
		if _, set := cfg.ConnConfig.RuntimeParams[setting]; !set {
			cfg.ConnConfig.RuntimeParams[setting] = value
		}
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
