// Package guard suspends projects whose live sending is hurting, or is
// about to hurt, everyone else's.
//
// Every project's email leaves through the same mail provider account, so
// one project sending to addresses that do not exist, or to people who
// call it spam, lowers delivery for all of them. Nobody reviews a project
// before it sends live; these checks are what stands in for that.
package guard

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jackedengineer/twixt/internal/billing"
	"github.com/jackedengineer/twixt/internal/store"
)

// Attention marks the log lines a person must act on. Alerting matches on it.
const Attention = "sending needs attention"

// Rules are the limits a project's recent live sending must stay within.
// A rate only counts once there are enough cases behind it: one bounce in
// ten emails is a typo, not a pattern.
type Rules struct {
	// Window is how far back deliveries are judged.
	Window time.Duration
	// A project is suspended at MinBounces permanent bounces that are also
	// BouncePercent of what it sent, and likewise for spam complaints.
	MinBounces, MinComplaints       int64
	BouncePercent, ComplaintPercent float64
	// CodesWindow is how far back codes are judged, and CodesGrace how long
	// a code is given to be entered before it counts. A project is
	// suspended when it sent MinCodes and under UsedPercent were entered:
	// codes nobody asked for are how a sign-up form is used to flood inboxes.
	CodesWindow, CodesGrace time.Duration
	MinCodes                int64
	UsedPercent             float64
	// Every is the least time between two checks.
	Every time.Duration
}

// DefaultRules are deliberately stricter than the mail provider's own
// advice (bounces under 2%, complaints under 0.1%, across the account):
// a project is stopped well before it can move the account's figures.
var DefaultRules = Rules{
	Window: 7 * 24 * time.Hour, MinBounces: 5, BouncePercent: 5, MinComplaints: 3, ComplaintPercent: 0.5,
	CodesWindow: 24 * time.Hour, CodesGrace: 15 * time.Minute, MinCodes: 50, UsedPercent: 10,
	Every: 30 * time.Second,
}

// Record is what a project has to show for its recent live sending.
type Record struct {
	Sent, Bounced, Complained, Codes, CodesUsed int64
}

// Verdict returns why r breaks the rules, or "" when it does not.
func (u Rules) Verdict(r Record) string {
	switch {
	case r.Complained >= u.MinComplaints && percent(r.Complained, r.Sent) >= u.ComplaintPercent:
		return billing.SuspendedComplaints
	case r.Bounced >= u.MinBounces && percent(r.Bounced, r.Sent) >= u.BouncePercent:
		return billing.SuspendedBounces
	case r.Codes >= u.MinCodes && percent(r.CodesUsed, r.Codes) < u.UsedPercent:
		return billing.SuspendedUnusedCodes
	}
	return ""
}

func percent(part, whole int64) float64 {
	if whole <= 0 {
		return 100 // something happened to a message we have no record of sending
	}
	return float64(part) * 100 / float64(whole)
}

// Guard runs the checks.
type Guard struct {
	pool  *pgxpool.Pool
	log   *slog.Logger
	rules Rules

	mu   sync.Mutex
	last time.Time
}

// New returns a Guard that applies rules.
func New(pool *pgxpool.Pool, log *slog.Logger, rules Rules) *Guard {
	return &Guard{pool: pool, log: log, rules: rules}
}

// RunOnce checks every project that may send live and suspends those
// breaking the rules, returning how many. It does nothing when it last ran
// less than Rules.Every ago, so it can be called from a tight loop. Any
// number of workers may run it at once: a project is suspended once.
func (g *Guard) RunOnce(ctx context.Context) (int, error) {
	g.mu.Lock()
	now := time.Now()
	if now.Sub(g.last) < g.rules.Every {
		g.mu.Unlock()
		return 0, nil
	}
	g.last = now
	g.mu.Unlock()

	rows, err := store.New(g.pool).LiveSendingRecords(ctx, store.LiveSendingRecordsParams{
		Since: now.Add(-g.rules.Window), CodesSince: now.Add(-g.rules.CodesWindow), CodesBefore: now.Add(-g.rules.CodesGrace),
	})
	if err != nil {
		return 0, fmt.Errorf("guard: read records: %w", err)
	}
	suspended := 0
	for _, row := range rows {
		r := Record{Sent: row.Sent, Bounced: row.Bounced, Complained: row.Complained, Codes: row.Codes, CodesUsed: row.CodesUsed}
		reason := g.rules.Verdict(r)
		if reason == "" {
			continue
		}
		did, err := billing.Suspend(ctx, g.pool, row.ProjectID, reason)
		if err != nil {
			return suspended, fmt.Errorf("guard: suspend: %w", err)
		}
		if !did {
			continue // another worker got there first
		}
		suspended++
		g.log.ErrorContext(ctx, Attention, "problem", "live sending suspended: "+reason, "project_id", row.ProjectID,
			"sent", r.Sent, "bounced", r.Bounced, "complained", r.Complained, "codes", r.Codes, "codes_used", r.CodesUsed)
	}
	return suspended, nil
}
