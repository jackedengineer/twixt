// Package ledger moves money between a project's prepaid wallet and the
// platform, as balanced double-entry transactions.
//
// Paying for a message is two steps. Reserve holds the price when the
// message is accepted, so a wallet can never be spent twice. When the
// outcome is known, Settle takes the held amount as revenue, or Release
// returns it to the wallet. A reservation is resolved exactly once.
//
// Every function takes the caller's database transaction, so money moves in
// the same commit as the state change it pays for. Each is idempotent on its
// reference: repeating a call with the same reference moves nothing.
//
// The invariants (entries sum to zero, entries are append-only, a wallet
// never goes negative) are enforced by the database, not by this package.
package ledger

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/jackedengineer/twixt/internal/id"
	"github.com/jackedengineer/twixt/internal/store"
)

// MicrosPerRupee is the number of ledger units in one rupee. Amounts are
// integers in micro-rupees because one email costs a fraction of a paisa.
const MicrosPerRupee int64 = 1_000_000

var (
	// ErrInsufficientFunds means the wallet cannot cover a reservation.
	ErrInsufficientFunds = errors.New("ledger: insufficient funds")
	// ErrNoReservation means there is no reservation with that reference
	// for the project.
	ErrNoReservation = errors.New("ledger: no such reservation")
	// ErrAlreadyResolved means the reservation was already settled or
	// released the other way.
	ErrAlreadyResolved = errors.New("ledger: reservation already resolved")
	// ErrInvalidAmount means an amount was zero or negative.
	ErrInvalidAmount = errors.New("ledger: amount must be positive")
)

const (
	platformFunding = "acct_platform_funding"
	platformRevenue = "acct_platform_revenue"

	kindTopUp   = "top_up"
	kindReserve = "reserve"
	kindSettle  = "settle"
	kindRelease = "release"
	// A refund returns money to the customer; its reversal puts it back
	// when the payment provider refuses.
	kindRefund         = "refund"
	kindRefundReversal = "refund_reversal"
	// A credit is money Twixt gives. It is kept apart from a top-up, which
	// a customer paid for and can have refunded.
	kindCredit = "credit"

	pgUniqueViolation = "23505"
	pgCheckViolation  = "23514"
)

// Balance is what a project holds, in micro-rupees.
type Balance struct {
	// Available can be spent on new messages.
	Available int64
	// Reserved is held for messages whose outcome is not yet known.
	Reserved int64
}

// GetBalance returns the project's current balance.
func GetBalance(ctx context.Context, db store.DBTX, projectID string) (Balance, error) {
	return BalanceOf(ctx, store.New(db), projectID)
}

// BalanceOf returns the project's current balance, read through q.
func BalanceOf(ctx context.Context, q *store.Queries, projectID string) (Balance, error) {
	rows, err := q.GetProjectLedgerAccounts(ctx, &projectID)
	if err != nil {
		return Balance{}, fmt.Errorf("ledger: read balance: %w", err)
	}
	var b Balance
	for _, r := range rows {
		switch r.Kind {
		case "wallet":
			b.Available = r.BalanceMicros
		case "reserved":
			b.Reserved = r.BalanceMicros
		}
	}
	return b, nil
}

// TopUp adds money to the wallet. The reference identifies the payment.
func TopUp(ctx context.Context, tx pgx.Tx, projectID string, amountMicros int64, reference string) error {
	if amountMicros <= 0 {
		return ErrInvalidAmount
	}
	return post(ctx, tx, projectID, kindTopUp, reference, func(a accounts) []entry {
		return []entry{{a.wallet, amountMicros}, {platformFunding, -amountMicros}}
	})
}

// Credit adds money Twixt is giving to the wallet. The reference says why.
func Credit(ctx context.Context, tx pgx.Tx, projectID string, amountMicros int64, reference string) error {
	if amountMicros <= 0 {
		return ErrInvalidAmount
	}
	return post(ctx, tx, projectID, kindCredit, reference, func(a accounts) []entry {
		return []entry{{a.wallet, amountMicros}, {platformFunding, -amountMicros}}
	})
}

// Refund takes money that is being returned to the customer out of the
// wallet. It returns ErrInsufficientFunds, leaving the caller's transaction
// usable, when the wallet no longer holds that much.
func Refund(ctx context.Context, tx pgx.Tx, projectID string, amountMicros int64, reference string) error {
	if amountMicros <= 0 {
		return ErrInvalidAmount
	}
	return post(ctx, tx, projectID, kindRefund, reference, func(a accounts) []entry {
		return []entry{{a.wallet, -amountMicros}, {platformFunding, amountMicros}}
	})
}

// ReverseRefund puts back the money of a refund that did not go through.
func ReverseRefund(ctx context.Context, tx pgx.Tx, projectID string, amountMicros int64, reference string) error {
	if amountMicros <= 0 {
		return ErrInvalidAmount
	}
	return post(ctx, tx, projectID, kindRefundReversal, reference, func(a accounts) []entry {
		return []entry{{a.wallet, amountMicros}, {platformFunding, -amountMicros}}
	})
}

// Reserve holds an amount from the wallet. The reference identifies what is
// being paid for, and is used later to settle or release. It returns
// ErrInsufficientFunds, leaving the caller's transaction usable, when the
// wallet cannot cover the amount.
func Reserve(ctx context.Context, tx pgx.Tx, projectID string, amountMicros int64, reference string) error {
	if amountMicros <= 0 {
		return ErrInvalidAmount
	}
	return post(ctx, tx, projectID, kindReserve, reference, func(a accounts) []entry {
		return []entry{{a.wallet, -amountMicros}, {a.reserved, amountMicros}}
	})
}

// Settle takes a reservation as revenue: the message was delivered.
func Settle(ctx context.Context, tx pgx.Tx, projectID, reference string) error {
	return resolve(ctx, tx, projectID, kindSettle, reference)
}

// Release returns a reservation to the wallet: the message was not charged.
func Release(ctx context.Context, tx pgx.Tx, projectID, reference string) error {
	return resolve(ctx, tx, projectID, kindRelease, reference)
}

func resolve(ctx context.Context, tx pgx.Tx, projectID, kind, reference string) error {
	return post(ctx, tx, projectID, kind, reference, func(a accounts) []entry {
		if a.reservedAmount <= 0 {
			return nil
		}
		if kind == kindSettle {
			return []entry{{a.reserved, -a.reservedAmount}, {platformRevenue, a.reservedAmount}}
		}
		// Wallet before reserved, the same order Reserve locks them in.
		return []entry{{a.wallet, a.reservedAmount}, {a.reserved, -a.reservedAmount}}
	})
}

type entry struct {
	account string
	amount  int64
}

type accounts struct {
	wallet, reserved string
	// reservedAmount is what the reservation with this reference holds;
	// only looked up when resolving.
	reservedAmount int64
}

// post records one balanced transaction inside a savepoint, so a rejected
// movement does not abort the caller's transaction.
func post(ctx context.Context, tx pgx.Tx, projectID, kind, reference string, build func(accounts) []entry) error {
	sp, err := tx.Begin(ctx)
	if err != nil {
		return fmt.Errorf("ledger: savepoint: %w", err)
	}
	defer sp.Rollback(ctx) //nolint:errcheck // no-op after a successful commit
	q := store.New(sp)

	acct, err := projectAccounts(ctx, q, projectID)
	if err != nil {
		return err
	}
	if kind == kindSettle || kind == kindRelease {
		acct.reservedAmount, err = q.GetLedgerTransactionAmount(ctx, store.GetLedgerTransactionAmountParams{
			Kind: kindReserve, Reference: reference, ProjectID: projectID, AccountID: acct.reserved,
		})
		if err != nil {
			return fmt.Errorf("ledger: read reservation: %w", err)
		}
		if acct.reservedAmount <= 0 {
			return ErrNoReservation
		}
	}

	txnID, err := q.CreateLedgerTransaction(ctx, store.CreateLedgerTransactionParams{
		ID: id.New("ltxn"), ProjectID: projectID, Kind: kind, Reference: reference,
	})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return nil // this exact movement is already recorded
	case isViolation(err, pgUniqueViolation, "ledger_transactions_resolution_idx"):
		return ErrAlreadyResolved
	case err != nil:
		return fmt.Errorf("ledger: record %s: %w", kind, err)
	}

	for _, e := range build(acct) {
		err := q.CreateLedgerEntry(ctx, store.CreateLedgerEntryParams{
			TransactionID: txnID, AccountID: e.account, AmountMicros: e.amount,
		})
		if isViolation(err, pgCheckViolation, "ledger_accounts_no_overdraft") {
			return ErrInsufficientFunds
		}
		if err != nil {
			return fmt.Errorf("ledger: record %s entry: %w", kind, err)
		}
	}
	if err := sp.Commit(ctx); err != nil {
		return fmt.Errorf("ledger: release savepoint: %w", err)
	}
	return nil
}

func projectAccounts(ctx context.Context, q *store.Queries, projectID string) (accounts, error) {
	for attempt := 0; attempt < 2; attempt++ {
		rows, err := q.GetProjectLedgerAccounts(ctx, &projectID)
		if err != nil {
			return accounts{}, fmt.Errorf("ledger: read accounts: %w", err)
		}
		var a accounts
		for _, r := range rows {
			switch r.Kind {
			case "wallet":
				a.wallet = r.ID
			case "reserved":
				a.reserved = r.ID
			}
		}
		if a.wallet != "" && a.reserved != "" {
			return a, nil
		}
		// First movement for this project: create its accounts.
		if err := q.EnsureProjectLedgerAccounts(ctx, store.EnsureProjectLedgerAccountsParams{
			WalletID: id.New("acct"), ReservedID: id.New("acct"), ProjectID: &projectID,
		}); err != nil {
			return accounts{}, fmt.Errorf("ledger: create accounts: %w", err)
		}
	}
	return accounts{}, errors.New("ledger: project accounts missing after creation")
}

func isViolation(err error, code, constraint string) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == code && pgErr.ConstraintName == constraint
}
