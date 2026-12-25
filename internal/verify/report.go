package verify

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/jackedengineer/twixt/internal/apikey"
	"github.com/jackedengineer/twixt/internal/auth"
	"github.com/jackedengineer/twixt/internal/email"
	"github.com/jackedengineer/twixt/internal/event"
	"github.com/jackedengineer/twixt/internal/id"
	"github.com/jackedengineer/twixt/internal/store"
)

// mayArrive says whether an attempt's message could still reach the person,
// or already has. A temporary bounce counts: mail servers report one for an
// out-of-office reply too, and that person is holding the code.
func mayArrive(a store.VerificationAttempt) bool {
	switch a.Status {
	case attemptQueued, attemptSent, attemptDelivered:
		return true
	}
	return a.Status == attemptUndelivered && deref(a.Reason) == reasonBouncedTemporarily
}

// standing orders what can be known about a message that was sent. Reports
// can repeat and arrive in any order; an attempt only ever moves up, so it
// ends in the same place whatever the order. Zero means never sent.
func standing(status, reason string) int {
	switch {
	case status == attemptSent:
		return 1
	case status == attemptUndelivered && reason == reasonBouncedTemporarily:
		return 2
	case status == attemptDelivered && reason == "":
		return 3
	case status == attemptUndelivered && reason == reasonBounced:
		return 4
	case status == attemptDelivered && reason == reasonComplained:
		return 5
	}
	return 0
}

// Record applies a mail provider's report about an emailed code: it updates
// the attempt, announces a bounce or a complaint, suppresses the address
// after a permanent bounce or a complaint, and fails a pending verification
// that no message can reach any more. All in one transaction.
//
// It is safe to call with the same report more than once. It returns
// email.ErrNotReady when the report overtook our own record of the send:
// offer it again shortly. A report about anything else is ignored.
func (s *Service) Record(ctx context.Context, r email.Report) error {
	if !strings.HasPrefix(r.EmailID, "att_") {
		return nil
	}
	var status, reason, announce, suppress string
	switch r.Type {
	case email.EventDelivered:
		status = attemptDelivered
	case email.EventBounced:
		status, reason, announce = attemptUndelivered, reasonBouncedTemporarily, event.VerificationBounced
		if r.Permanent {
			reason, suppress = reasonBounced, email.SuppressedHardBounce
		}
	case email.EventComplained:
		status, reason, announce, suppress = attemptDelivered, reasonComplained, event.VerificationComplained, email.SuppressedComplaint
	default:
		return nil
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("verify: begin: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
	q := store.New(tx)

	// Locked first, as the API does, so a check or a resend cannot interleave.
	row, err := q.LockVerificationOfAttempt(ctx, r.EmailID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("verify: lock: %w", err)
	}
	v, err := load(ctx, q, row)
	if err != nil {
		return fmt.Errorf("verify: read attempts: %w", err)
	}
	a := v.Attempts[slices.IndexFunc(v.Attempts, func(a store.VerificationAttempt) bool { return a.ID == r.EmailID })]
	if row.Mode != string(apikey.Live) || a.Channel != ChannelEmail || row.ToEmail == nil {
		return nil
	}
	if a.Status == attemptQueued {
		return email.ErrNotReady
	}
	known := standing(a.Status, deref(a.Reason))
	if known == 0 || standing(status, reason) <= known {
		return nil // never sent, already recorded, or overtaken by something surer
	}

	if err := q.SetVerificationAttemptOutcome(ctx, store.SetVerificationAttemptOutcomeParams{ID: a.ID, Status: status, Reason: nilIfEmpty(reason)}); err != nil {
		return fmt.Errorf("verify: record outcome: %w", err)
	}
	if suppress != "" {
		// The address the code was sent to, not the one in the report: a
		// bounce can name the mailbox it was forwarded to.
		if _, err := q.CreateSuppression(ctx, store.CreateSuppressionParams{
			ID: id.New("sup"), ProjectID: row.ProjectID, Mode: row.Mode, Address: *row.ToEmail, Reason: suppress, VerificationID: &row.ID,
		}); err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("verify: suppress: %w", err)
		}
	}
	if v, err = load(ctx, q, row); err != nil {
		return fmt.Errorf("verify: read attempts: %w", err)
	}
	if announce != "" {
		if err := emit(ctx, q, auth.Principal{ProjectID: row.ProjectID, Mode: apikey.Mode(row.Mode)}, announce, v); err != nil {
			return err
		}
	}
	if err := failIfUnreachable(ctx, q, v); err != nil {
		return fmt.Errorf("verify: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("verify: commit: %w", err)
	}
	return nil
}
