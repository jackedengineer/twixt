// Package billing decides whether a project may spend on a live message.
package billing

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/jackedengineer/twixt/internal/fault"
	"github.com/jackedengineer/twixt/internal/ledger"
	"github.com/jackedengineer/twixt/internal/store"
)

// Hold checks that the project may send a live message costing cost, and
// reserves that amount from its wallet under reference. It returns
// fault.ErrProjectSuspended, fault.ErrSpendCapReached or
// fault.ErrInsufficientBalance when it may not.
//
// Everything happens in tx, so a request that fails afterwards leaves no
// hold behind and counts nothing towards the day's spend. If the message is
// later given up without being sent, GiveBack takes it off the day again.
func Hold(ctx context.Context, tx pgx.Tx, projectID string, cost int64, reference string) error {
	q := store.New(tx)
	// The row lock makes a project's live sends take turns, so two of them
	// cannot both fit the same remaining daily allowance.
	proj, err := q.LockProjectForSending(ctx, projectID)
	if err != nil {
		return fmt.Errorf("billing: lock project: %w", err)
	}
	if proj.SuspendedAt != nil {
		return fault.ErrProjectSuspended
	}
	spent, err := q.LiveSpendToday(ctx, projectID)
	if err != nil {
		return fmt.Errorf("billing: read today's spend: %w", err)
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
		return fmt.Errorf("billing: reserve: %w", err)
	}
	// After the ledger, here and in GiveBack: two transactions that took
	// these locks in different orders could wait on each other.
	if err := q.AddLiveSpend(ctx, store.AddLiveSpendParams{ProjectID: projectID, AmountMicros: cost}); err != nil {
		return fmt.Errorf("billing: count today's spend: %w", err)
	}
	return nil
}

// GiveBack takes a live message that was never sent off the spend of the
// day it was accepted on, so it no longer counts against that day's limit.
// Call it after the ledger has released the message's hold, in the same
// transaction.
func GiveBack(ctx context.Context, tx pgx.Tx, projectID string, cost int64, acceptedAt time.Time) error {
	if cost == 0 {
		return nil
	}
	err := store.New(tx).ReturnLiveSpend(ctx, store.ReturnLiveSpendParams{ProjectID: projectID, AmountMicros: cost, AcceptedAt: acceptedAt})
	if err != nil {
		return fmt.Errorf("billing: give back today's spend: %w", err)
	}
	return nil
}
