// Package email sends transactional email and records what happened to it.
//
// An email's status is a summary; its events are the record. Every event
// about one recipient names that recipient, so a message to several people
// can be delivered to some and bounce for others without losing detail.
//
// Test mode simulates delivery inside the request's transaction and sends
// nothing. Live mode holds the cost from the wallet and queues the email in
// that same transaction; a Deliverer hands it to the mail provider later.
package email

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jackedengineer/twixt/internal/apikey"
	"github.com/jackedengineer/twixt/internal/auth"
	"github.com/jackedengineer/twixt/internal/event"
	"github.com/jackedengineer/twixt/internal/fault"
	"github.com/jackedengineer/twixt/internal/id"
	"github.com/jackedengineer/twixt/internal/ledger"
	"github.com/jackedengineer/twixt/internal/store"
)

// Statuses of an email, from least to most severe. With several
// recipients the status is the most severe outcome among them.
const (
	StatusQueued     = "queued"
	StatusSent       = "sent"
	StatusDelivered  = "delivered"
	StatusBounced    = "bounced"
	StatusComplained = "complained"
	StatusFailed     = "failed"
)

// Event types. These names are also the webhook event names.
const (
	EventQueued     = "email.queued"
	EventSent       = event.EmailSent
	EventDelivered  = event.EmailDelivered
	EventBounced    = event.EmailBounced
	EventComplained = event.EmailComplained
	EventFailed     = event.EmailFailed
)

// Test mode never sends. Every recipient is treated as delivered except
// these, which rehearse the outcomes an integration must handle.
const (
	// TestRecipientBounce hard-bounces, as a mistyped address would.
	TestRecipientBounce = "undeliverable@twixt.test"
	// TestRecipientComplaint is delivered, then marked as spam.
	TestRecipientComplaint = "complaint@twixt.test"
)

// ErrNotFound means no such email exists for this project and mode.
var ErrNotFound = errors.New("email: not found")

// SendParams is a request to send one email.
type SendParams struct {
	From                 string
	To, Cc, Bcc, ReplyTo []string
	Subject, HTML, Text  string
	Headers              map[string]string
	Tags                 []string
	Metadata             map[string]string
}

// Email is an email with its events, oldest first.
type Email struct {
	store.Email
	Events []store.EmailEvent
}

// Options configures live sending.
type Options struct {
	// Live says a mail provider is configured, so live emails can be
	// queued. Without it every live request is refused.
	Live bool
	// PriceMicros is what one recipient of a live email costs, in
	// micro-rupees.
	PriceMicros int64
}

// Service sends and reads emails.
type Service struct {
	pool *pgxpool.Pool
	opts Options
}

// New returns a Service backed by pool.
func New(pool *pgxpool.Pool, opts Options) *Service { return &Service{pool: pool, opts: opts} }

// Send records an email. In test mode it also records a simulated
// delivery; in live mode it holds the cost and queues the email.
func (s *Service) Send(ctx context.Context, sc auth.Principal, p SendParams) (Email, error) {
	in, ierr := validate(p)
	if ierr != nil {
		return Email{}, ierr
	}
	live := sc.Mode == apikey.Live
	if live && !s.opts.Live {
		return Email{}, fault.ErrLiveUnavailable
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Email{}, fmt.Errorf("email: begin: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
	q := store.New(tx)

	args := store.CreateEmailParams{
		ID: id.New("em"), ProjectID: sc.ProjectID, Mode: string(sc.Mode), Status: StatusQueued,
		FromAddress: in.from, ToAddresses: in.to, Cc: in.cc, Bcc: in.bcc, ReplyTo: in.replyTo,
		Subject: in.subject, Html: nilIfEmpty(p.HTML), TextBody: nilIfEmpty(p.Text),
		Headers: in.headers, Tags: in.tags, Metadata: in.metadata,
	}
	if live {
		// Each recipient is a separate message to the provider.
		args.CostMicros = s.opts.PriceMicros * int64(len(in.recipients))
		if err := hold(ctx, tx, q, sc.ProjectID, args.CostMicros, args.ID); err != nil {
			return Email{}, err
		}
		now := time.Now()
		args.NextAttemptAt = &now
	}
	row, err := q.CreateEmail(ctx, args)
	if err != nil {
		return Email{}, fmt.Errorf("email: create: %w", err)
	}

	if live {
		// The Deliverer takes it from here, after this commits.
		if _, err := q.CreateEmailEvent(ctx, store.CreateEmailEventParams{ID: id.New("evt"), EmailID: row.ID, Type: EventQueued}); err != nil {
			return Email{}, fmt.Errorf("email: record queued: %w", err)
		}
	} else {
		status, err := simulate(ctx, q, sc, row, in.recipients)
		if err != nil {
			return Email{}, fmt.Errorf("email: record events: %w", err)
		}
		if row, err = q.SetEmailStatus(ctx, store.SetEmailStatusParams{ID: row.ID, Status: status}); err != nil {
			return Email{}, fmt.Errorf("email: set status: %w", err)
		}
	}
	events, err := q.ListEmailEvents(ctx, []string{row.ID})
	if err != nil {
		return Email{}, fmt.Errorf("email: read events: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return Email{}, fmt.Errorf("email: commit: %w", err)
	}
	return Email{Email: row, Events: events}, nil
}

// hold checks that the project may send a live message costing cost, and
// reserves that amount from its wallet under reference. Everything happens
// in tx, so a request that fails later leaves no hold behind.
func hold(ctx context.Context, tx pgx.Tx, q *store.Queries, projectID string, cost int64, reference string) error {
	// The row lock makes a project's live sends take turns, so two of them
	// cannot both fit the same remaining daily allowance.
	proj, err := q.LockProjectForSending(ctx, projectID)
	if err != nil {
		return fmt.Errorf("email: lock project: %w", err)
	}
	if proj.LiveEnabledAt == nil {
		return fault.ErrProjectNotLive
	}
	spent, err := q.LiveEmailSpendToday(ctx, projectID)
	if err != nil {
		return fmt.Errorf("email: read today's spend: %w", err)
	}
	if spent+cost > proj.DailySpendCapMicros {
		return fault.ErrSpendCapReached
	}
	if cost == 0 {
		return nil
	}
	err = ledger.Reserve(ctx, tx, projectID, cost, reference)
	if errors.Is(err, ledger.ErrInsufficientFunds) {
		return fault.ErrInsufficientBalance
	}
	if err != nil {
		return fmt.Errorf("email: reserve: %w", err)
	}
	return nil
}

// Get returns one email.
func (s *Service) Get(ctx context.Context, sc auth.Principal, emailID string) (Email, error) {
	q := store.New(s.pool)
	row, err := q.GetEmail(ctx, store.GetEmailParams{ID: emailID, ProjectID: sc.ProjectID, Mode: string(sc.Mode)})
	if errors.Is(err, pgx.ErrNoRows) {
		return Email{}, ErrNotFound
	}
	if err != nil {
		return Email{}, fmt.Errorf("email: get: %w", err)
	}
	events, err := q.ListEmailEvents(ctx, []string{row.ID})
	if err != nil {
		return Email{}, fmt.Errorf("email: read events: %w", err)
	}
	return Email{Email: row, Events: events}, nil
}

// ListParams filters and pages a listing, newest first.
type ListParams struct {
	Status        string
	StartingAfter string
	Limit         int
}

// List returns a page of emails and whether more follow.
func (s *Service) List(ctx context.Context, sc auth.Principal, p ListParams) ([]Email, bool, error) {
	q := store.New(s.pool)
	args := store.ListEmailsParams{
		ProjectID: sc.ProjectID, Mode: string(sc.Mode), Status: nilIfEmpty(p.Status),
		RowLimit: int32(p.Limit) + 1, //nolint:gosec // bounded by the caller
	}
	if p.StartingAfter != "" {
		cursor, err := q.GetEmail(ctx, store.GetEmailParams{ID: p.StartingAfter, ProjectID: sc.ProjectID, Mode: string(sc.Mode)})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, false, &fault.Input{
				Code: "parameter_invalid", Param: "starting_after",
				Message:    "starting_after does not match an email in this project.",
				Suggestion: "Pass the id of the last email from the previous page.",
			}
		}
		if err != nil {
			return nil, false, fmt.Errorf("email: read cursor: %w", err)
		}
		args.AfterCreatedAt, args.AfterID = &cursor.CreatedAt, &cursor.ID
	}
	rows, err := q.ListEmails(ctx, args)
	if err != nil {
		return nil, false, fmt.Errorf("email: list: %w", err)
	}
	hasMore := len(rows) > p.Limit
	if hasMore {
		rows = rows[:p.Limit]
	}
	ids := make([]string, len(rows))
	for i, r := range rows {
		ids[i] = r.ID
	}
	events, err := q.ListEmailEvents(ctx, ids)
	if err != nil {
		return nil, false, fmt.Errorf("email: read events: %w", err)
	}
	byID := map[string][]store.EmailEvent{}
	for _, e := range events {
		byID[e.EmailID] = append(byID[e.EmailID], e)
	}
	page := make([]Email, len(rows))
	for i, r := range rows {
		page[i] = Email{Email: r, Events: byID[r.ID]}
	}
	return page, hasMore, nil
}

// Bounce explains why a recipient did not receive an email.
type Bounce struct {
	// Type is permanent (do not retry) or transient.
	Type         string `json:"type"`
	Reason       string `json:"reason"`
	SMTPResponse string `json:"smtp_response"`
	Suggestion   string `json:"suggestion"`
}

// Complaint records that a recipient marked the email as spam.
type Complaint struct {
	Type       string `json:"type"`
	Suggestion string `json:"suggestion"`
}

// Failure explains why an email was never sent. It was not charged.
type Failure struct {
	Reason     string `json:"reason"`
	Suggestion string `json:"suggestion"`
}

// Detail is the structured part of an event, stored as JSON.
type Detail struct {
	Bounce    *Bounce    `json:"bounce,omitempty"`
	Complaint *Complaint `json:"complaint,omitempty"`
	Failure   *Failure   `json:"failure,omitempty"`
}

// simulate writes what test mode makes happen to an email: each step is
// added to the timeline and, except for queueing, recorded as an event
// with the email as it stood at that moment. It returns the final status.
func simulate(ctx context.Context, q *store.Queries, sc auth.Principal, row store.Email, recipients []string) (string, error) {
	cur := Email{Email: row}
	add := func(typ, status string, recipient *string, d *Detail) error {
		var detail []byte
		if d != nil {
			detail, _ = json.Marshal(d) // plain structs always encode
		}
		ev, err := q.CreateEmailEvent(ctx, store.CreateEmailEventParams{
			ID: id.New("evt"), EmailID: row.ID, Type: typ, Recipient: recipient, Detail: detail,
		})
		if err != nil {
			return err
		}
		cur.Events = append(cur.Events, ev)
		cur.Status = status
		if typ == EventQueued {
			return nil
		}
		// The event shares its id with the timeline entry it announces.
		return event.Record(ctx, q, sc, event.New{ID: ev.ID, Type: typ, ObjectType: "email", ObjectID: row.ID, Snapshot: ToWire(cur)})
	}
	if err := add(EventQueued, StatusQueued, nil, nil); err != nil {
		return "", err
	}
	if err := add(EventSent, StatusSent, nil, nil); err != nil {
		return "", err
	}
	status := StatusDelivered
	for _, r := range recipients {
		switch r {
		case TestRecipientBounce:
			if status != StatusComplained {
				status = StatusBounced
			}
			if err := add(EventBounced, status, &r, &Detail{Bounce: &Bounce{
				Type: "permanent", Reason: "mailbox_not_found", SMTPResponse: "550 5.1.1 user unknown",
				Suggestion: "The address does not exist. Ask the user to correct it, and do not send to it again.",
			}}); err != nil {
				return "", err
			}
		case TestRecipientComplaint:
			if err := add(EventDelivered, status, &r, nil); err != nil {
				return "", err
			}
			status = StatusComplained
			if err := add(EventComplained, status, &r, &Detail{Complaint: &Complaint{
				Type:       "abuse",
				Suggestion: "The recipient marked this email as spam. Stop sending to this address.",
			}}); err != nil {
				return "", err
			}
		default:
			if err := add(EventDelivered, status, &r, nil); err != nil {
				return "", err
			}
		}
	}
	return status, nil
}

func nilIfEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
