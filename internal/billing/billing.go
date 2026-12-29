// Package billing decides whether a project may spend on a live message.
package billing

import (
	"context"
	"errors"
	"fmt"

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
// hold behind. The message's own row must be written in the same
// transaction: it is what counts towards the day's spend.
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
	return nil
}
