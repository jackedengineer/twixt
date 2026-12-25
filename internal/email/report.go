package email

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/jackedengineer/twixt/internal/apikey"
	"github.com/jackedengineer/twixt/internal/auth"
	"github.com/jackedengineer/twixt/internal/event"
	"github.com/jackedengineer/twixt/internal/id"
	"github.com/jackedengineer/twixt/internal/store"
)

// Bounce reasons. New ones may be added.
const (
	BounceMailboxNotFound = "mailbox_not_found"
	BounceSuppressed      = "suppressed_by_provider"
	BounceRejected        = "rejected_by_recipient"
	BounceMailboxFull     = "mailbox_full"
	BounceTooLarge        = "message_too_large"
	BounceContentRejected = "content_rejected"
	BounceTemporary       = "temporary_failure"
)

var bounceSuggestions = map[string]string{
	BounceMailboxNotFound: "The address does not exist. Ask the user to correct it, and do not send to it again.",
	BounceSuppressed:      "The mail provider refuses this address because it bounced or complained before. Do not send to it again.",
	BounceRejected:        "The recipient's mail server refused the message for good. Do not send to this address again.",
	BounceMailboxFull:     "The recipient's mailbox is full. You can try again later.",
	BounceTooLarge:        "The message is larger than the recipient's mail server accepts. Send a smaller one.",
	BounceContentRejected: "The recipient's mail server refused the content, often as suspected spam. Review the message before sending it again.",
	BounceTemporary:       "The recipient's mail server could not accept the message for now. You can try again later.",
}

// ErrNotReady means a report arrived before the email it is about was
// recorded as sent. Offer the report again shortly.
var ErrNotReady = errors.New("email: report is ahead of the email")

// Outcome is what happened to one recipient.
type Outcome struct {
	// Address is the recipient's bare address.
	Address string
	// SMTPResponse is the receiving server's answer, for bounces.
	SMTPResponse string
}

// Report is what the mail provider says happened to an email after it was
// sent.
type Report struct {
	// EmailID is the id the message was sent under: a Twixt email's, or a
	// verification attempt's when the message carried a code.
	EmailID string
	// Type is EventDelivered, EventBounced or EventComplained.
	Type       string
	Recipients []Outcome
	// Permanent and BounceReason describe a bounce.
	Permanent    bool
	BounceReason string
	// ComplaintType is the kind of complaint, when the mailbox provider
	// says; "abuse" means marked as spam.
	ComplaintType string
}

// severity orders statuses; an email's status only ever moves up.
var severity = map[string]int{StatusQueued: 0, StatusSent: 1, StatusDelivered: 2, StatusBounced: 3, StatusComplained: 4}

var reportStatus = map[string]string{EventDelivered: StatusDelivered, EventBounced: StatusBounced, EventComplained: StatusComplained}

// Record applies a provider's report: it adds an event for each recipient,
// raises the email's status, announces each event and, for a permanent
// bounce or a complaint, suppresses the address. All in one transaction.
//
// It is safe to call with the same report more than once; providers
// deliver reports at least once. A report about an email Twixt does not
// know is ignored, and so is one about a verification code, which
// verify.Service.Record applies.
func (s *Service) Record(ctx context.Context, r Report) error {
	status, ok := reportStatus[r.Type]
	if !ok || !strings.HasPrefix(r.EmailID, "em_") {
		return nil
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("email: begin: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
	q := store.New(tx)

	row, err := q.LockEmailForWorker(ctx, r.EmailID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("email: read: %w", err)
	}
	switch {
	case row.Mode != string(apikey.Live) || row.Status == StatusFailed:
		return nil // nothing was sent, so nothing can have happened to it
	case row.Status == StatusQueued:
		// The provider's report overtook our own record of the send.
		return ErrNotReady
	}
	events, err := q.ListEmailEvents(ctx, []string{row.ID})
	if err != nil {
		return fmt.Errorf("email: read events: %w", err)
	}
	cur := Email{Email: row, Events: events}
	tenant := auth.Principal{ProjectID: row.ProjectID, Mode: apikey.Mode(row.Mode)}

	for _, o := range r.Recipients {
		addr := strings.ToLower(strings.TrimSpace(o.Address))
		if addr == "" {
			continue
		}
		var detail []byte
		suppress := ""
		switch r.Type {
		case EventBounced:
			b := &Bounce{Type: "transient", Reason: r.BounceReason, SMTPResponse: o.SMTPResponse, Suggestion: bounceSuggestions[r.BounceReason]}
			if r.Permanent {
				b.Type, suppress = "permanent", SuppressedHardBounce
			}
			detail, _ = json.Marshal(Detail{Bounce: b}) // plain structs always encode
		case EventComplained:
			typ := r.ComplaintType
			if typ == "" {
				typ = "abuse"
			}
			detail, _ = json.Marshal(Detail{Complaint: &Complaint{Type: typ, Suggestion: "The recipient marked this email as spam. Stop sending to this address."}})
			suppress = SuppressedComplaint
		}
		ev, err := q.CreateEmailOutcomeEvent(ctx, store.CreateEmailOutcomeEventParams{ID: id.New("evt"), EmailID: row.ID, Type: r.Type, Recipient: &addr, Detail: detail})
		if errors.Is(err, pgx.ErrNoRows) {
			continue // already recorded
		}
		if err != nil {
			return fmt.Errorf("email: record event: %w", err)
		}
		cur.Events = append(cur.Events, ev)
		if severity[status] > severity[cur.Status] {
			if cur.Email, err = q.SetEmailStatus(ctx, store.SetEmailStatusParams{ID: row.ID, Status: status}); err != nil {
				return fmt.Errorf("email: set status: %w", err)
			}
		}
		if suppress != "" {
			if _, err := q.CreateSuppression(ctx, store.CreateSuppressionParams{
				ID: id.New("sup"), ProjectID: row.ProjectID, Mode: row.Mode, Address: addr, Reason: suppress, EmailID: &row.ID,
			}); err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return fmt.Errorf("email: suppress: %w", err)
			}
		}
		// The event shares its id with the timeline entry it announces.
		if err := event.Record(ctx, q, tenant, event.New{ID: ev.ID, Type: r.Type, ObjectType: "email", ObjectID: row.ID, Snapshot: ToWire(cur)}); err != nil {
			return err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("email: commit: %w", err)
	}
	return nil
}
