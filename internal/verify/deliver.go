package verify

import (
	"context"
	"errors"
	"fmt"
	"html"
	"log/slog"
	"math"
	"slices"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jackedengineer/twixt/internal/apikey"
	"github.com/jackedengineer/twixt/internal/auth"
	"github.com/jackedengineer/twixt/internal/billing"
	"github.com/jackedengineer/twixt/internal/email"
	"github.com/jackedengineer/twixt/internal/event"
	"github.com/jackedengineer/twixt/internal/ledger"
	"github.com/jackedengineer/twixt/internal/project"
	"github.com/jackedengineer/twixt/internal/store"
)

// codeRetryDelays is how long to wait after each temporary failure. A code
// is only useful while the person is still looking at the form, so the
// retries are few and close together.
var codeRetryDelays = []time.Duration{5 * time.Second, 20 * time.Second, time.Minute}

// MaxCodeSendAttempts is how many times one code is offered to a provider.
var MaxCodeSendAttempts = len(codeRetryDelays) + 1

const (
	codeSendTimeout = 20 * time.Second
	// codeRecordTimeout is how long reading what to send and recording
	// what became of it may take.
	codeRecordTimeout = 10 * time.Second
	// codeLease must exceed the two together: a claimed attempt reappears
	// for other workers only when its lease lapses.
	codeLease       = time.Minute
	codeBatch       = 50
	codeConcurrency = 8
)

// Deliverer sends the codes of live verifications and settles their cost:
// charged when the provider accepts the message, returned when it is never
// sent. Any number can run at once without repeating each other.
//
// Delivery is at-least-once: if the process dies after the provider accepts
// a message and before that is recorded, the same code is sent again. It is
// charged once either way. Being told to stop is not dying: see RunOnce.
type Deliverer struct {
	pool   *pgxpool.Pool
	sender email.Sender
	opts   Options
	from   string
	log    *slog.Logger
}

// NewDeliverer returns a Deliverer that emails codes through sender, from
// the address from. opts must carry the same CodeSecret the API uses.
func NewDeliverer(pool *pgxpool.Pool, sender email.Sender, opts Options, from string, log *slog.Logger) *Deliverer {
	return &Deliverer{pool: pool, sender: sender, opts: opts, from: from, log: log}
}

// RunOnce sends every code that is due and reports how many it attempted.
//
// ctx ending tells it to stop, as a deploy does. It then finishes the
// attempts it has begun and hands back those it has not, so the worker that
// takes over neither repeats a code nor keeps anybody waiting for one.
func (d *Deliverer) RunOnce(ctx context.Context) (int, error) {
	due, err := store.New(d.pool).ClaimDueVerificationAttempts(ctx, store.ClaimDueVerificationAttemptsParams{
		Lease: pgtype.Interval{Microseconds: codeLease.Microseconds(), Valid: true}, Batch: codeBatch,
	})
	if err != nil {
		return 0, fmt.Errorf("verify: claim due: %w", err)
	}
	var wg sync.WaitGroup
	slots := make(chan struct{}, codeConcurrency)
	for _, a := range due {
		wg.Add(1)
		slots <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-slots }()
			if err := d.attempt(ctx, a); err != nil {
				d.log.ErrorContext(ctx, "code attempt not recorded", "attempt_id", a.ID, "error", err)
			}
		}()
	}
	wg.Wait()
	return len(due), nil
}

func (d *Deliverer) attempt(ctx context.Context, a store.VerificationAttempt) error {
	stopping := ctx.Err() != nil
	// From here ctx no longer ends when the worker is told to stop. An
	// attempt abandoned half way leaves nobody knowing whether the provider
	// took the message, and the next worker would send it again.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), codeSendTimeout+codeRecordTimeout)
	defer cancel()
	q := store.New(d.pool)
	if stopping {
		return q.ReleaseVerificationAttempt(ctx, a.ID)
	}
	v, err := q.GetVerificationForWorker(ctx, a.VerificationID)
	if err != nil {
		return fmt.Errorf("read verification: %w", err)
	}
	left := time.Until(v.ExpiresAt)
	// A code nobody can use any more is not worth sending or charging for.
	if v.Status != StatusPending || left <= 0 || v.ToEmail == nil {
		return d.close(ctx, a, attemptSkipped, "verification_ended")
	}
	// Asked again here because an earlier code to this address can bounce
	// while this one waits its turn.
	switch blocked, err := suppressed(ctx, q, v); {
	case err != nil:
		return err
	case blocked:
		return d.close(ctx, a, attemptSkipped, reasonSuppressed)
	}

	name, err := q.GetProjectNameForWorker(ctx, v.ProjectID)
	if err != nil {
		return fmt.Errorf("read project name: %w", err)
	}

	sendCtx, done := context.WithTimeout(ctx, codeSendTimeout)
	providerID, err := d.sender.Send(sendCtx, codeEmail(a.ID, d.from, *v.ToEmail, project.PublicName(name), d.opts.code(v, a.Address), left))
	done()

	var rejected *email.RejectedError
	switch {
	case err == nil:
		return d.sent(ctx, v, a, providerID)
	case errors.As(err, &rejected):
		return d.close(ctx, a, attemptUndelivered, rejected.Reason)
	case int(a.SendAttempts) >= MaxCodeSendAttempts:
		d.log.WarnContext(ctx, "code given up", "attempt_id", a.ID, "attempts", a.SendAttempts, "error", err)
		return d.close(ctx, a, attemptUndelivered, email.ReasonProviderUnavailable)
	}
	next := time.Now().Add(codeRetryDelays[a.SendAttempts-1])
	d.log.WarnContext(ctx, "code attempt failed, will retry", "attempt_id", a.ID, "attempt", a.SendAttempts, "error", err)
	return q.RescheduleVerificationAttempt(ctx, store.RescheduleVerificationAttemptParams{ID: a.ID, NextAttemptAt: &next})
}

// sent records that the provider accepted the message and charges for it.
func (d *Deliverer) sent(ctx context.Context, v store.Verification, a store.VerificationAttempt, providerID string) error {
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
	n, err := store.New(tx).MarkVerificationAttemptSent(ctx, store.MarkVerificationAttemptSentParams{ID: a.ID, ProviderMessageID: &providerID})
	if err != nil {
		return fmt.Errorf("mark sent: %w", err)
	}
	if n == 0 {
		return nil // no longer queued: another worker recorded the outcome
	}
	if a.CostMicros > 0 {
		if err := ledger.Settle(ctx, tx, v.ProjectID, a.ID); err != nil {
			return fmt.Errorf("settle hold: %w", err)
		}
	}
	return tx.Commit(ctx)
}

// close ends an attempt that was never sent and returns its hold. If that
// leaves a pending verification with no message on its way, the
// verification fails, so the customer hears about it instead of waiting
// for a code that will not come.
func (d *Deliverer) close(ctx context.Context, a store.VerificationAttempt, status, reason string) error {
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
	q := store.New(tx)

	// Locked first, as the API does, so a check or a resend cannot interleave.
	row, err := q.LockVerificationForWorker(ctx, a.VerificationID)
	if err != nil {
		return fmt.Errorf("lock verification: %w", err)
	}
	n, err := q.CloseVerificationAttempt(ctx, store.CloseVerificationAttemptParams{ID: a.ID, Status: status, Reason: &reason})
	if err != nil {
		return fmt.Errorf("close attempt: %w", err)
	}
	if n == 0 {
		return nil
	}
	if a.CostMicros > 0 {
		if err := ledger.Release(ctx, tx, row.ProjectID, a.ID); err != nil {
			return fmt.Errorf("release hold: %w", err)
		}
		if err := billing.GiveBack(ctx, tx, row.ProjectID, a.CostMicros, a.CreatedAt); err != nil {
			return err
		}
	}
	v, err := load(ctx, q, row)
	if err != nil {
		return err
	}
	if err := failIfUnreachable(ctx, q, v); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// failIfUnreachable ends a pending verification none of whose messages can
// still reach the person. One that has run out of time is left to expire,
// which is what happened to it.
func failIfUnreachable(ctx context.Context, q *store.Queries, v Verification) error {
	if v.Status != StatusPending || !time.Now().Before(v.ExpiresAt) || slices.ContainsFunc(v.Attempts, mayArrive) {
		return nil
	}
	var err error
	if v.Verification, err = q.EndVerification(ctx, store.EndVerificationParams{ID: v.ID, Status: StatusFailed, Reason: ptr("undeliverable")}); err != nil {
		return fmt.Errorf("end verification: %w", err)
	}
	return emit(ctx, q, auth.Principal{ProjectID: v.ProjectID, Mode: apikey.Mode(v.Mode)}, event.VerificationFailed, v)
}

// codeEmail is the message that carries a code. The code leads the subject
// so it can be read from a notification without opening the email. app is
// who the code is for, or "" if the project has no name to show; without it
// people report as spam a code they asked for but do not recognise.
func codeEmail(attemptID, from, to, app, code string, left time.Duration) email.Message {
	minutes := int(math.Ceil(left.Minutes()))
	unit := "minutes"
	if minutes == 1 {
		unit = "minute"
	}
	what, sentBy := "verification code", ""
	if app != "" {
		what, sentBy = app+" verification code", "Sent by Twixt for "+app+"."
	}
	text := fmt.Sprintf("Your %s is %s.\n\nIt expires in %d %s. If you did not ask for it, you can ignore this email.\n", what, code, minutes, unit)
	footer := ""
	if sentBy != "" {
		text += "\n" + sentBy + "\n"
		footer = `<p style="font-size:13px;line-height:20px;color:#6b7280">` + html.EscapeString(sentBy) + `</p>`
	}
	body := fmt.Sprintf(`<!doctype html><html><body style="font-family:-apple-system,Segoe UI,Roboto,Helvetica,Arial,sans-serif;font-size:16px;line-height:24px;color:#111827">`+
		`<p>Your %s is</p>`+
		`<p style="font-size:32px;line-height:40px;font-weight:600;letter-spacing:4px;margin:8px 0 16px">%s</p>`+
		`<p style="color:#4b5563">It expires in %d %s. If you did not ask for it, you can ignore this email.</p>`+
		`%s</body></html>`, html.EscapeString(what), html.EscapeString(code), minutes, unit, footer)
	return email.Message{
		ID: attemptID, From: from, To: []string{to},
		Subject: code + " is your " + what, Text: text, HTML: body,
	}
}
