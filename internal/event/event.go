// Package event records that something happened to an object.
//
// An event is written in the same database transaction as the change it
// describes, carrying a snapshot of the object as the API returns it. So an
// event exists exactly when the change was committed, and webhook delivery,
// which happens later from these rows, can never announce something that
// did not happen or miss something that did.
package event

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jackedengineer/twixt/internal/auth"
	"github.com/jackedengineer/twixt/internal/id"
	"github.com/jackedengineer/twixt/internal/store"
)

// Event types. They are part of the public contract: add, never rename.
const (
	VerificationCreated    = "verification.created"
	VerificationVerified   = "verification.verified"
	VerificationFailed     = "verification.failed"
	VerificationExpired    = "verification.expired"
	VerificationCanceled   = "verification.canceled"
	VerificationBlocked    = "verification.blocked"
	VerificationBounced    = "verification.bounced"
	VerificationComplained = "verification.complained"

	EmailSent       = "email.sent"
	EmailDelivered  = "email.delivered"
	EmailBounced    = "email.bounced"
	EmailComplained = "email.complained"
	EmailFailed     = "email.failed"

	DomainVerified = "domain.verified"
	DomainFailed   = "domain.failed"

	BalanceToppedUp       = "balance.topped_up"
	BalanceRefunded       = "balance.refunded"
	BalanceRefundReversed = "balance.refund_reversed"
	BalanceCredited       = "balance.credited"

	ProjectSuspended = "project.suspended"
	ProjectResumed   = "project.resumed"
)

// Types lists every event type a webhook endpoint can subscribe to.
var Types = []string{
	VerificationCreated, VerificationVerified, VerificationFailed,
	VerificationExpired, VerificationCanceled, VerificationBlocked,
	VerificationBounced, VerificationComplained,
	EmailSent, EmailDelivered, EmailBounced, EmailComplained, EmailFailed,
	DomainVerified, DomainFailed,
	BalanceToppedUp, BalanceRefunded, BalanceRefundReversed, BalanceCredited,
	ProjectSuspended, ProjectResumed,
}

// New describes an event to record.
type New struct {
	// ID is optional; one is generated when empty.
	ID         string
	Type       string
	ObjectType string
	ObjectID   string
	// Snapshot is the object as the API returns it right now.
	Snapshot any
}

// Record writes an event for the tenant using q, which must belong to the
// transaction making the change.
func Record(ctx context.Context, q *store.Queries, tenant auth.Principal, e New) error {
	data, err := json.Marshal(e.Snapshot)
	if err != nil {
		return fmt.Errorf("event: encode %s snapshot: %w", e.Type, err)
	}
	if e.ID == "" {
		e.ID = id.New("evt")
	}
	if err := q.CreateEvent(ctx, store.CreateEventParams{
		ID: e.ID, ProjectID: tenant.ProjectID, Mode: string(tenant.Mode),
		Type: e.Type, ObjectType: e.ObjectType, ObjectID: e.ObjectID, Data: data,
	}); err != nil {
		return fmt.Errorf("event: record %s: %w", e.Type, err)
	}
	return nil
}
