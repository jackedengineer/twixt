package billing

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jackedengineer/twixt/internal/apikey"
	"github.com/jackedengineer/twixt/internal/auth"
	"github.com/jackedengineer/twixt/internal/event"
	"github.com/jackedengineer/twixt/internal/ledger"
	"github.com/jackedengineer/twixt/internal/money"
	"github.com/jackedengineer/twixt/internal/store"
)

// Why a project's live sending is suspended. These are public: add, never
// rename.
const (
	// Too many of its emails reached addresses that do not exist.
	SuspendedBounces = "bounces"
	// Too many recipients marked its emails as spam.
	SuspendedComplaints = "complaints"
	// Almost none of the codes it sent were ever entered.
	SuspendedUnusedCodes = "unused_codes"
	// Money it was spending was disputed or taken back.
	SuspendedPayment = "payment"
	// A person at Twixt stopped it.
	SuspendedManual = "manual"
)

// Balance is a project's wallet, and whether it may send live, as the API
// returns it.
type Balance struct {
	Object          string       `json:"object"`
	Available       money.Amount `json:"available"`
	Reserved        money.Amount `json:"reserved"`
	DailySpendLimit money.Amount `json:"daily_spend_limit"`
	SpentToday      money.Amount `json:"spent_today"`
	Live            bool         `json:"live"`
	Suspension      *Suspension  `json:"suspension"`
}

// Suspension says why and when live sending was stopped.
type Suspension struct {
	Reason      string    `json:"reason"`
	SuspendedAt time.Time `json:"suspended_at"`
}

// BalanceOf reads the project's balance through q.
func BalanceOf(ctx context.Context, q *store.Queries, projectID string) (Balance, error) {
	b, err := ledger.BalanceOf(ctx, q, projectID)
	if err != nil {
		return Balance{}, err
	}
	proj, err := q.GetProjectSending(ctx, projectID)
	if err != nil {
		return Balance{}, fmt.Errorf("billing: read project: %w", err)
	}
	spent, err := q.LiveSpendToday(ctx, projectID)
	if err != nil {
		return Balance{}, fmt.Errorf("billing: read today's spend: %w", err)
	}
	out := Balance{
		Object: "balance", Available: money.FromMicros(b.Available), Reserved: money.FromMicros(b.Reserved),
		DailySpendLimit: money.FromMicros(proj.DailySpendCapMicros), SpentToday: money.FromMicros(spent),
		Live: proj.SuspendedAt == nil,
	}
	if proj.SuspendedAt != nil {
		out.Suspension = &Suspension{Reason: *proj.SuspendedReason, SuspendedAt: *proj.SuspendedAt}
	}
	return out, nil
}

// Suspend stops a project's live sending and records the event. It reports
// whether it did: false when there is no such project, or it is suspended
// already, in which case the first reason stands.
func Suspend(ctx context.Context, pool *pgxpool.Pool, projectID, reason string) (bool, error) {
	return inTx(ctx, pool, func(q *store.Queries) (bool, error) { return SuspendIn(ctx, q, projectID, reason) })
}

// Resume switches a suspended project's live sending back on and records
// the event. The sending checks judge it from this moment, not on what it
// sent before. It reports whether it did.
func Resume(ctx context.Context, pool *pgxpool.Pool, projectID string) (bool, error) {
	return inTx(ctx, pool, func(q *store.Queries) (bool, error) { return ResumeIn(ctx, q, projectID) })
}

// SuspendIn is Suspend within the transaction q belongs to.
func SuspendIn(ctx context.Context, q *store.Queries, projectID, reason string) (bool, error) {
	n, err := q.SuspendProject(ctx, store.SuspendProjectParams{ID: projectID, Reason: &reason})
	return announceSending(ctx, q, projectID, event.ProjectSuspended, n, err)
}

// ResumeIn is Resume within the transaction q belongs to.
func ResumeIn(ctx context.Context, q *store.Queries, projectID string) (bool, error) {
	n, err := q.ResumeProject(ctx, projectID)
	return announceSending(ctx, q, projectID, event.ProjectResumed, n, err)
}

// announceSending records the event for a change that affected n projects.
func announceSending(ctx context.Context, q *store.Queries, projectID, eventType string, n int64, err error) (bool, error) {
	if err != nil {
		return false, fmt.Errorf("billing: %s: %w", eventType, err)
	}
	if n == 0 {
		return false, nil
	}
	b, err := BalanceOf(ctx, q, projectID)
	if err != nil {
		return false, err
	}
	// Live sending is what changed, so these are live events.
	if err := event.Record(ctx, q, auth.Principal{ProjectID: projectID, Mode: apikey.Live}, event.New{
		Type: eventType, ObjectType: "balance", ObjectID: projectID, Snapshot: b,
	}); err != nil {
		return false, err
	}
	return true, nil
}

func inTx(ctx context.Context, pool *pgxpool.Pool, change func(*store.Queries) (bool, error)) (bool, error) {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return false, fmt.Errorf("billing: begin: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
	did, err := change(store.New(tx))
	if err != nil || !did {
		return false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return false, fmt.Errorf("billing: commit: %w", err)
	}
	return true, nil
}
