// Package operator is what the people who run Twixt can do from the admin
// screens: find any project, give it credit, and stop or limit its live
// sending. It is the only package that reads and changes projects without a
// tenant, so its caller must check Allows first.
//
// Every change commits together with a record of who made it.
package operator

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jackedengineer/twixt/internal/billing"
	"github.com/jackedengineer/twixt/internal/event"
	"github.com/jackedengineer/twixt/internal/id"
	"github.com/jackedengineer/twixt/internal/ledger"
	"github.com/jackedengineer/twixt/internal/money"
	"github.com/jackedengineer/twixt/internal/store"
)

// The most one credit can add, and the highest daily limit that can be set.
// They are far above ordinary use, and stop a slip of the finger.
const (
	MaxCreditMicros     = 1_000 * ledger.MicrosPerRupee
	MaxSpendLimitMicros = 10_000 * ledger.MicrosPerRupee
)

// sendingWindow is how far back a project's sending is counted.
const sendingWindow = 7 * 24 * time.Hour

var (
	// ErrNoProject means there is no such project.
	ErrNoProject = errors.New("operator: no such project")
	// ErrAmount means an amount is outside what may be given or set.
	ErrAmount = errors.New("operator: amount out of range")
	// ErrReferenceReused means a credit's reference already names a
	// different amount.
	ErrReferenceReused = errors.New("operator: reference used for another amount")
)

// Options configure the service.
type Options struct {
	// Emails are the operators' addresses, in lower case.
	Emails []string
	// SignupCreditSlots is how many new accounts start with credit.
	SignupCreditSlots int
}

// Service finds and changes projects on an operator's behalf.
type Service struct {
	pool *pgxpool.Pool
	opts Options
}

// New returns the service.
func New(pool *pgxpool.Pool, opts Options) *Service {
	return &Service{pool: pool, opts: opts}
}

// Allows reports whether the person with this address is an operator. The
// address must be one a sign-in has proved. A nil service allows nobody.
func (s *Service) Allows(email string) bool {
	return s != nil && email != "" && slices.Contains(s.opts.Emails, strings.ToLower(email))
}

// Summary is how much there is.
type Summary struct {
	Object             string `json:"object"`
	Users              int64  `json:"users"`
	Projects           int64  `json:"projects"`
	SignupCreditsGiven int64  `json:"signup_credits_given"`
	SignupCreditSlots  int    `json:"signup_credit_slots"`
}

// Project is a project as an operator sees it.
type Project struct {
	ID              string              `json:"id"`
	Object          string              `json:"object"`
	Name            string              `json:"name"`
	Owners          []string            `json:"owners"`
	CreatedAt       time.Time           `json:"created_at"`
	Available       money.Amount        `json:"available"`
	DailySpendLimit money.Amount        `json:"daily_spend_limit"`
	Live            bool                `json:"live"`
	Suspension      *billing.Suspension `json:"suspension"`
	Sending         Sending             `json:"sending"`
}

// Sending counts a project's recent live messages.
type Sending struct {
	Sent       int64 `json:"sent"`
	Bounced    int64 `json:"bounced"`
	Complained int64 `json:"complained"`
}

// Summary counts the accounts and projects.
func (s *Service) Summary(ctx context.Context) (Summary, error) {
	r, err := store.New(s.pool).OperatorSummary(ctx)
	if err != nil {
		return Summary{}, fmt.Errorf("operator: summary: %w", err)
	}
	return Summary{Object: "admin_summary", Users: r.Users, Projects: r.Projects, SignupCreditsGiven: r.SignupCreditsGiven, SignupCreditSlots: s.opts.SignupCreditSlots}, nil
}

// Projects lists projects, newest first, and whether there are more. query
// is part of a name or an owner's address, or a whole id. after is the last
// project of the previous page; it returns ErrNoProject if that is unknown.
func (s *Service) Projects(ctx context.Context, query, after string, limit int) ([]Project, bool, error) {
	q := store.New(s.pool)
	p := store.OperatorListProjectsParams{Q: strings.TrimSpace(query), RowLimit: int32(limit) + 1} //nolint:gosec // the caller bounds limit
	if after != "" {
		at, err := q.OperatorProjectCursor(ctx, after)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, false, ErrNoProject
		}
		if err != nil {
			return nil, false, fmt.Errorf("operator: read cursor: %w", err)
		}
		p.AfterCreatedAt, p.AfterID = &at, &after
	}
	rows, err := q.OperatorListProjects(ctx, p)
	if err != nil {
		return nil, false, fmt.Errorf("operator: list projects: %w", err)
	}
	more := len(rows) > limit
	if more {
		rows = rows[:limit]
	}
	out, err := withSending(ctx, q, rows)
	return out, more, err
}

// Credit gives a project money from Twixt. The reference identifies the
// credit: repeating it with the same amount adds nothing.
func (s *Service) Credit(ctx context.Context, userID, projectID string, amountMicros int64, reference string) (Project, error) {
	// A whole number of paise, so the wallet shows what was typed.
	if amountMicros <= 0 || amountMicros > MaxCreditMicros || amountMicros%(ledger.MicrosPerRupee/100) != 0 {
		return Project{}, ErrAmount
	}
	// Apart from the references Twixt itself uses, such as the sign-up credit.
	reference = "operator_" + reference
	return s.change(ctx, userID, projectID, "credit", &amountMicros, func(tx pgx.Tx, q *store.Queries) (bool, error) {
		given, err := q.GetWalletTransaction(ctx, store.GetWalletTransactionParams{ProjectID: projectID, Kind: "credit", Reference: reference})
		switch {
		case err == nil && given.AmountMicros == amountMicros:
			return false, nil
		case err == nil:
			return false, ErrReferenceReused
		case !errors.Is(err, pgx.ErrNoRows):
			return false, fmt.Errorf("operator: read credit: %w", err)
		}
		if err := ledger.Credit(ctx, tx, projectID, amountMicros, reference); err != nil {
			return false, fmt.Errorf("operator: credit: %w", err)
		}
		return true, billing.Announce(ctx, q, projectID, event.BalanceCredited, "credit", reference)
	})
}

// Suspend stops a project's live sending.
func (s *Service) Suspend(ctx context.Context, userID, projectID string) (Project, error) {
	return s.change(ctx, userID, projectID, "suspend", nil, func(_ pgx.Tx, q *store.Queries) (bool, error) {
		return billing.SuspendIn(ctx, q, projectID, billing.SuspendedManual)
	})
}

// Resume switches a suspended project's live sending back on.
func (s *Service) Resume(ctx context.Context, userID, projectID string) (Project, error) {
	return s.change(ctx, userID, projectID, "resume", nil, func(_ pgx.Tx, q *store.Queries) (bool, error) {
		return billing.ResumeIn(ctx, q, projectID)
	})
}

// SetSpendLimit sets what a project may spend on live messages in a day.
func (s *Service) SetSpendLimit(ctx context.Context, userID, projectID string, amountMicros int64) (Project, error) {
	if amountMicros < 0 || amountMicros > MaxSpendLimitMicros {
		return Project{}, ErrAmount
	}
	return s.change(ctx, userID, projectID, "spend_limit", &amountMicros, func(_ pgx.Tx, q *store.Queries) (bool, error) {
		n, err := q.SetProjectSpendCap(ctx, store.SetProjectSpendCapParams{ID: projectID, CapMicros: amountMicros})
		if err != nil {
			return false, fmt.Errorf("operator: set spend limit: %w", err)
		}
		return n > 0, nil
	})
}

// change runs one change to a project and, if it changed anything, records
// who made it, in one transaction. It returns the project as it then is.
func (s *Service) change(ctx context.Context, userID, projectID, action string, amountMicros *int64, do func(pgx.Tx, *store.Queries) (bool, error)) (Project, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Project{}, fmt.Errorf("operator: begin: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
	q := store.New(tx)
	_, err = q.LockProject(ctx, projectID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Project{}, ErrNoProject
	}
	if err != nil {
		return Project{}, fmt.Errorf("operator: lock project: %w", err)
	}
	did, err := do(tx, q)
	if err != nil {
		return Project{}, err
	}
	if did {
		if err := q.RecordOperatorAction(ctx, store.RecordOperatorActionParams{
			ID: id.New("opa"), UserID: userID, ProjectID: projectID, Action: action, AmountMicros: amountMicros,
		}); err != nil {
			return Project{}, fmt.Errorf("operator: record %s: %w", action, err)
		}
	}
	row, err := q.OperatorGetProject(ctx, projectID)
	if err != nil {
		return Project{}, fmt.Errorf("operator: read project: %w", err)
	}
	out, err := withSending(ctx, q, []store.OperatorListProjectsRow{store.OperatorListProjectsRow(row)})
	if err != nil {
		return Project{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Project{}, fmt.Errorf("operator: commit: %w", err)
	}
	return out[0], nil
}

func withSending(ctx context.Context, q *store.Queries, rows []store.OperatorListProjectsRow) ([]Project, error) {
	ids := make([]string, len(rows))
	for i, r := range rows {
		ids[i] = r.ID
	}
	counts, err := q.OperatorSendingCounts(ctx, store.OperatorSendingCountsParams{ProjectIds: ids, Since: time.Now().Add(-sendingWindow)})
	if err != nil {
		return nil, fmt.Errorf("operator: count sending: %w", err)
	}
	sending := make(map[string]Sending, len(counts))
	for _, c := range counts {
		sending[c.ProjectID] = Sending{Sent: c.Sent, Bounced: c.Bounced, Complained: c.Complained}
	}
	out := make([]Project, len(rows))
	for i, r := range rows {
		out[i] = Project{
			ID: r.ID, Object: "admin_project", Name: r.Name, Owners: r.Owners, CreatedAt: r.CreatedAt,
			Available: money.FromMicros(r.AvailableMicros), DailySpendLimit: money.FromMicros(r.DailySpendCapMicros),
			Live: r.SuspendedAt == nil, Sending: sending[r.ID],
		}
		if r.SuspendedAt != nil {
			out[i].Suspension = &billing.Suspension{Reason: *r.SuspendedReason, SuspendedAt: *r.SuspendedAt}
		}
	}
	return out, nil
}
