package email

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jackedengineer/twixt/internal/apikey"
	"github.com/jackedengineer/twixt/internal/auth"
	"github.com/jackedengineer/twixt/internal/billing"
	"github.com/jackedengineer/twixt/internal/event"
	"github.com/jackedengineer/twixt/internal/id"
	"github.com/jackedengineer/twixt/internal/ledger"
	"github.com/jackedengineer/twixt/internal/store"
)

// Message is one email as a mail provider needs it.
type Message struct {
	// ID is the Twixt email id, for the provider to carry as a tag.
	ID                   string
	From                 string
	To, Cc, Bcc, ReplyTo []string
	Subject, HTML, Text  string
	Headers              map[string]string
}

// Sender hands a message to a mail provider.
//
// A nil error means the provider accepted the message and will try to
// deliver it; the string is the provider's id for it. A *RejectedError
// means the provider will never accept this message. Any other error is
// taken as temporary and the message is tried again.
//
// Errors are logged, so they must not contain an email address or any part
// of the message.
type Sender interface {
	Send(ctx context.Context, m Message) (providerID string, err error)
}

// Reasons an email fails. They are part of the public contract.
const (
	ReasonSenderNotVerified   = "sender_not_verified"
	ReasonRejected            = "rejected_by_provider"
	ReasonProviderUnavailable = "provider_unavailable"
)

// RejectedError is a provider's permanent refusal.
type RejectedError struct {
	// Reason is one of the Reason constants.
	Reason string
}

func (e *RejectedError) Error() string { return "email: rejected: " + e.Reason }

var suggestions = map[string]string{
	ReasonSenderNotVerified:   "The from address belongs to a domain that is not verified for this project. Verify the domain, then send again.",
	ReasonRejected:            "The mail provider refused this message. Check the from address, the recipients and the headers, then send again.",
	ReasonProviderUnavailable: "The mail provider could not be reached after several tries. You were not charged. Send the email again.",
}

// sendRetryDelays is how long to wait after each temporary failure: about
// twenty minutes in all. An email somebody is waiting for is worth little
// after that, so it is better to fail and say so.
var sendRetryDelays = []time.Duration{10 * time.Second, time.Minute, 5 * time.Minute, 15 * time.Minute}

// MaxSendAttempts is how many times an email is offered to the provider.
var MaxSendAttempts = len(sendRetryDelays) + 1

const (
	sendTimeout = 30 * time.Second
	// recordTimeout is how long recording what became of an email may take.
	recordTimeout = 10 * time.Second
	// sendLease must exceed the two together: a claimed email reappears
	// for other workers only when its lease lapses.
	sendLease       = 2 * time.Minute
	sendBatch       = 50
	sendConcurrency = 8
)

// Deliverer hands queued live emails to the mail provider and settles
// their cost.
//
// Money follows the outcome: the hold taken when the email was queued is
// charged when the provider accepts the message and returned when the
// email fails, in the same transaction as the status change.
//
// Delivery is at-least-once. If the process dies after the provider accepts
// a message and before that is recorded, the email is offered again when
// its lease lapses and the recipient may receive it twice. It is charged
// once either way: the ledger resolves a hold exactly once. Being told to
// stop is not dying: see RunOnce.
type Deliverer struct {
	pool   *pgxpool.Pool
	sender Sender
	log    *slog.Logger
}

// NewDeliverer returns a Deliverer that sends through sender.
func NewDeliverer(pool *pgxpool.Pool, sender Sender, log *slog.Logger) *Deliverer {
	return &Deliverer{pool: pool, sender: sender, log: log}
}

// RunOnce attempts every email that is due and reports how many. Any
// number of Deliverers can run at once without repeating each other.
//
// ctx ending tells it to stop, as a deploy does. It then finishes the
// emails it has begun and hands back those it has not, so the worker that
// takes over neither repeats an email nor leaves one waiting.
func (d *Deliverer) RunOnce(ctx context.Context) (int, error) {
	due, err := store.New(d.pool).ClaimDueEmails(ctx, store.ClaimDueEmailsParams{
		Lease: pgtype.Interval{Microseconds: sendLease.Microseconds(), Valid: true}, Batch: sendBatch,
	})
	if err != nil {
		return 0, fmt.Errorf("email: claim due: %w", err)
	}
	var wg sync.WaitGroup
	slots := make(chan struct{}, sendConcurrency)
	for _, row := range due {
		wg.Add(1)
		slots <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-slots }()
			if err := d.attempt(ctx, row); err != nil {
				d.log.ErrorContext(ctx, "email attempt not recorded", "email_id", row.ID, "error", err)
			}
		}()
	}
	wg.Wait()
	return len(due), nil
}

func (d *Deliverer) attempt(ctx context.Context, row store.Email) error {
	stopping := ctx.Err() != nil
	// From here ctx no longer ends when the worker is told to stop. An
	// email abandoned half way leaves nobody knowing whether the provider
	// took it, and the next worker would send it again.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), sendTimeout+recordTimeout)
	defer cancel()
	if stopping {
		return store.New(d.pool).ReleaseEmail(ctx, row.ID)
	}
	m := Message{
		ID: row.ID, From: row.FromAddress, To: row.ToAddresses, Cc: row.Cc, Bcc: row.Bcc, ReplyTo: row.ReplyTo,
		Subject: row.Subject, Headers: map[string]string{},
	}
	if row.Html != nil {
		m.HTML = *row.Html
	}
	if row.TextBody != nil {
		m.Text = *row.TextBody
	}
	_ = json.Unmarshal(row.Headers, &m.Headers) // written by us as a string map

	sendCtx, done := context.WithTimeout(ctx, sendTimeout)
	providerID, err := d.sender.Send(sendCtx, m)
	done()

	var rejected *RejectedError
	switch {
	case err == nil:
		return d.finish(ctx, row, providerID, "")
	case errors.As(err, &rejected):
		return d.finish(ctx, row, "", rejected.Reason)
	case int(row.SendAttempts) >= MaxSendAttempts:
		d.log.WarnContext(ctx, "email given up", "email_id", row.ID, "attempts", row.SendAttempts, "error", err)
		return d.finish(ctx, row, "", ReasonProviderUnavailable)
	}
	next := time.Now().Add(sendRetryDelays[row.SendAttempts-1])
	d.log.WarnContext(ctx, "email attempt failed, will retry", "email_id", row.ID, "attempt", row.SendAttempts, "error", err)
	return store.New(d.pool).RescheduleEmail(ctx, store.RescheduleEmailParams{ID: row.ID, NextAttemptAt: &next})
}

// finish records the outcome of an email, announces it and settles the
// money, all in one transaction. An empty failure means it was sent.
func (d *Deliverer) finish(ctx context.Context, row store.Email, providerID, failure string) error {
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
	q := store.New(tx)

	typ, resolve := EventSent, ledger.Settle
	var detail []byte
	if failure == "" {
		row, err = q.MarkEmailSent(ctx, store.MarkEmailSentParams{ID: row.ID, ProviderMessageID: &providerID})
	} else {
		typ, resolve = EventFailed, ledger.Release
		detail, _ = json.Marshal(Detail{Failure: &Failure{Reason: failure, Suggestion: suggestions[failure]}}) // plain structs always encode
		row, err = q.MarkEmailFailed(ctx, row.ID)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return nil // no longer queued: another worker recorded the outcome
	}
	if err != nil {
		return fmt.Errorf("set status: %w", err)
	}

	ev, err := q.CreateEmailEvent(ctx, store.CreateEmailEventParams{ID: id.New("evt"), EmailID: row.ID, Type: typ, Detail: detail})
	if err != nil {
		return fmt.Errorf("record timeline: %w", err)
	}
	events, err := q.ListEmailEvents(ctx, []string{row.ID})
	if err != nil {
		return fmt.Errorf("read timeline: %w", err)
	}
	tenant := auth.Principal{ProjectID: row.ProjectID, Mode: apikey.Mode(row.Mode)}
	if err := event.Record(ctx, q, tenant, event.New{
		ID: ev.ID, Type: typ, ObjectType: "email", ObjectID: row.ID, Snapshot: ToWire(Email{Email: row, Events: events}),
	}); err != nil {
		return err
	}
	if row.CostMicros > 0 {
		if err := resolve(ctx, tx, row.ProjectID, row.ID); err != nil {
			return fmt.Errorf("settle hold: %w", err)
		}
		if failure != "" {
			if err := billing.GiveBack(ctx, tx, row.ProjectID, row.CostMicros, row.CreatedAt); err != nil {
				return err
			}
		}
	}
	return tx.Commit(ctx)
}

// AcceptAll is a Sender that accepts every message and sends nothing. It
// lets the whole live path, including money, be exercised on a developer's
// machine with no mail provider.
type AcceptAll struct{}

// Send accepts m without sending it.
func (AcceptAll) Send(_ context.Context, m Message) (string, error) { return "dev-" + m.ID, nil }
