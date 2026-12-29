// Package payment lets customers add money to their wallet, and returns it.
//
// The provider's API is the only authority on what was paid. A webhook, or
// the customer's browser saying it finished, only prompts a look: neither
// can credit a wallet. A lost webhook therefore costs time, not money, and
// a forged one achieves nothing.
//
// The provider account may be shared with other applications. Their orders
// match no row here and are ignored.
package payment

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jackedengineer/twixt/internal/billing"
	"github.com/jackedengineer/twixt/internal/event"
	"github.com/jackedengineer/twixt/internal/fault"
	"github.com/jackedengineer/twixt/internal/id"
	"github.com/jackedengineer/twixt/internal/ledger"
	"github.com/jackedengineer/twixt/internal/razorpay"
	"github.com/jackedengineer/twixt/internal/store"
)

const (
	// MinMicros is the smallest top-up.
	MinMicros = 100 * ledger.MicrosPerRupee
	// MaxMicros is the largest, which bounds the cost of a mistake.
	MaxMicros = 10_000 * ledger.MicrosPerRupee
	// maxUnpaid is how many unpaid top-ups a project may start in an hour,
	// so that nobody can fill the provider account with orders.
	maxUnpaid = 20

	microsPerPaisa = ledger.MicrosPerRupee / 100
)

// Status of a top-up or a refund.
const (
	statusPaid      = "paid"
	statusPending   = "pending"
	statusProcessed = "processed"
	statusFailed    = "failed"
)

// attention is logged when money needs a person. An alarm watches for it,
// so changing the words means changing deploy/aws/server.yaml.
const attention = "payment needs attention"

var (
	// ErrDisabled means no payment provider is configured.
	ErrDisabled = errors.New("payment: no provider configured")
	// ErrProvider means the provider could not be reached or misbehaved.
	ErrProvider = errors.New("payment: provider unavailable")
	// ErrTooMany means the project has started too many unpaid top-ups.
	ErrTooMany = errors.New("payment: too many unpaid top-ups")
	// ErrNotFound means the project has no such top-up.
	ErrNotFound = errors.New("payment: no such top-up")
	// ErrAmount means a top-up or refund amount cannot be used.
	ErrAmount = errors.New("payment: amount out of range, or more than is left of the payment")
	// ErrNotPaid means there is nothing to refund.
	ErrNotPaid = errors.New("payment: top-up is not paid")
)

// Service adds money to wallets and returns it.
type Service struct {
	pool *pgxpool.Pool
	// api is nil when payments are switched off.
	api *razorpay.Client
	log *slog.Logger
}

// New returns a Service. A nil client switches payments off.
func New(pool *pgxpool.Pool, api *razorpay.Client, log *slog.Logger) *Service {
	return &Service{pool: pool, api: api, log: log}
}

// Enabled reports whether customers can add money.
func (s *Service) Enabled() bool { return s != nil && s.api != nil }

// KeyID is the provider key the browser pays with.
func (s *Service) KeyID() string { return s.api.KeyID() }

// Start creates an order for the customer to pay. Only an approved project
// can: money taken from one that can never spend it would have to go back.
func (s *Service) Start(ctx context.Context, projectID, userID string, micros int64) (store.TopUp, error) {
	if !s.Enabled() {
		return store.TopUp{}, ErrDisabled
	}
	if micros < MinMicros || micros > MaxMicros || micros%microsPerPaisa != 0 {
		return store.TopUp{}, ErrAmount
	}
	q := store.New(s.pool)
	proj, err := q.GetProjectSending(ctx, projectID)
	if err != nil {
		return store.TopUp{}, fmt.Errorf("payment: read project: %w", err)
	}
	if proj.SuspendedAt != nil {
		return store.TopUp{}, fault.ErrProjectSuspended
	}
	n, err := q.CountRecentUnpaidTopUps(ctx, projectID)
	if err != nil {
		return store.TopUp{}, fmt.Errorf("payment: count top-ups: %w", err)
	}
	if n >= maxUnpaid {
		return store.TopUp{}, ErrTooMany
	}
	// The order comes first. If the row then fails to be stored, nobody
	// ever sees the order, so it cannot be paid.
	topUpID := id.New("tup")
	order, err := s.api.CreateOrder(ctx, micros/microsPerPaisa, topUpID)
	if err != nil {
		return store.TopUp{}, errors.Join(ErrProvider, err)
	}
	t, err := q.CreateTopUp(ctx, store.CreateTopUpParams{
		ID: topUpID, ProjectID: projectID, CreatedBy: userID, AmountMicros: micros,
		ProviderOrderID: order.ID, CheckIn: interval(nextTopUpCheck(0)),
	})
	if err != nil {
		return store.TopUp{}, fmt.Errorf("payment: store top-up: %w", err)
	}
	return t, nil
}

// Check asks the provider about a project's top-up now, for a customer who
// has just paid, and returns it. If the provider cannot be asked, it
// returns what is known: the worker keeps asking.
func (s *Service) Check(ctx context.Context, projectID, topUpID string) (store.TopUp, error) {
	t, err := store.New(s.pool).GetProjectTopUp(ctx, store.GetProjectTopUpParams{ID: topUpID, ProjectID: projectID})
	if errors.Is(err, pgx.ErrNoRows) {
		return t, ErrNotFound
	}
	if err != nil {
		return t, fmt.Errorf("payment: read top-up: %w", err)
	}
	if t.Status == statusPaid || !s.Enabled() {
		return t, nil
	}
	checked, err := s.settle(ctx, t)
	if errors.Is(err, ErrProvider) {
		s.log.WarnContext(ctx, "top-up check postponed", "top_up_id", t.ID, "error", err)
		return t, nil
	}
	return checked, err
}

// settle credits the wallet if the provider says the order was paid. It is
// safe to run any number of times, at once or later.
func (s *Service) settle(ctx context.Context, t store.TopUp) (store.TopUp, error) {
	payments, err := s.api.OrderPayments(ctx, t.ProviderOrderID)
	if err != nil {
		return t, errors.Join(ErrProvider, err)
	}
	paise := t.AmountMicros / microsPerPaisa
	for _, p := range payments {
		if p.Status != razorpay.PaymentAuthorized && p.Status != razorpay.PaymentCaptured && p.Status != razorpay.PaymentRefunded {
			continue
		}
		if p.OrderID != t.ProviderOrderID || p.Currency != "INR" || p.Amount != paise || p.AmountRefunded != 0 {
			s.log.ErrorContext(ctx, attention, "problem", "a payment does not match its top-up and was not credited",
				"top_up_id", t.ID, "payment_id", p.ID, "payment_status", p.Status, "refunded_paise", p.AmountRefunded)
			continue
		}
		if p.Status == razorpay.PaymentAuthorized {
			// The account normally captures by itself. Capturing here means
			// that a change to that setting, which other applications may
			// share, cannot send customers' money back.
			captured, err := s.api.Capture(ctx, p.ID, paise)
			if err != nil {
				// Including "already captured": the next look will see it.
				return t, errors.Join(ErrProvider, err)
			}
			if captured.Status != razorpay.PaymentCaptured {
				continue
			}
		}
		return s.credit(ctx, t.ID, p.ID)
	}
	return t, nil
}

// credit adds a paid top-up to the wallet, once.
func (s *Service) credit(ctx context.Context, topUpID, paymentID string) (store.TopUp, error) {
	var t store.TopUp
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		var err error
		if t, err = q.LockTopUp(ctx, topUpID); err != nil {
			return fmt.Errorf("payment: lock top-up: %w", err)
		}
		if t.Status == statusPaid {
			return nil
		}
		if err := ledger.TopUp(ctx, tx, t.ProjectID, t.AmountMicros, t.ID); err != nil {
			return err
		}
		if t, err = q.MarkTopUpPaid(ctx, store.MarkTopUpPaidParams{ID: t.ID, ProviderPaymentID: &paymentID}); err != nil {
			return fmt.Errorf("payment: mark paid: %w", err)
		}
		return billing.Announce(ctx, q, t.ProjectID, event.BalanceToppedUp, "top_up", t.ID)
	})
	return t, err
}

// Refund returns part or all of a paid top-up. The money leaves the wallet
// at once, so it cannot also be spent; the worker then sends the refund to
// the provider and follows it. It returns ledger.ErrInsufficientFunds if
// the wallet no longer holds that much.
func (s *Service) Refund(ctx context.Context, topUpID string, micros int64) (store.TopUpRefund, error) {
	if micros <= 0 || micros%microsPerPaisa != 0 {
		return store.TopUpRefund{}, ErrAmount
	}
	var r store.TopUpRefund
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		t, err := q.LockTopUp(ctx, topUpID)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("payment: lock top-up: %w", err)
		}
		if t.Status != statusPaid {
			return ErrNotPaid
		}
		refunded, err := q.SumTopUpRefunds(ctx, t.ID)
		if err != nil {
			return fmt.Errorf("payment: sum refunds: %w", err)
		}
		if refunded+micros > t.AmountMicros {
			return ErrAmount
		}
		if r, err = q.CreateTopUpRefund(ctx, store.CreateTopUpRefundParams{ID: id.New("rfd"), TopUpID: t.ID, ProjectID: t.ProjectID, AmountMicros: micros}); err != nil {
			return fmt.Errorf("payment: store refund: %w", err)
		}
		if err := ledger.Refund(ctx, tx, t.ProjectID, micros, r.ID); err != nil {
			return err
		}
		return billing.Announce(ctx, q, t.ProjectID, event.BalanceRefunded, "refund", r.ID)
	})
	return r, err
}

// advance moves a pending refund on: sends it if it was not sent, or asks
// how it went.
func (s *Service) advance(ctx context.Context, r store.TopUpRefund) error {
	q := store.New(s.pool)
	var got razorpay.Refund
	var err error
	if r.ProviderRefundID != nil {
		got, err = s.api.GetRefund(ctx, *r.ProviderRefundID)
	} else {
		var t store.TopUp
		if t, err = q.GetTopUp(ctx, r.TopUpID); err != nil {
			return fmt.Errorf("payment: read top-up: %w", err)
		}
		if got, err = s.send(ctx, t, r); err != nil {
			var refused *razorpay.RefusedError
			if errors.As(err, &refused) {
				return s.fail(ctx, r, refused.Reason)
			}
		} else if err := q.SetTopUpRefundProviderID(ctx, store.SetTopUpRefundProviderIDParams{ID: r.ID, ProviderRefundID: &got.ID}); err != nil {
			return fmt.Errorf("payment: store refund id: %w", err)
		}
	}
	if err != nil {
		return errors.Join(ErrProvider, err)
	}
	switch got.Status {
	case razorpay.RefundProcessed:
		return q.FinishTopUpRefund(ctx, store.FinishTopUpRefundParams{ID: r.ID, Status: statusProcessed})
	case razorpay.RefundFailed:
		return s.fail(ctx, r, "the refund failed after it was accepted")
	}
	return nil
}

// send creates the refund at the provider. When it is refused, an earlier
// attempt whose answer was lost may still have worked, so look before
// believing it: the money must not be both returned and spendable.
func (s *Service) send(ctx context.Context, t store.TopUp, r store.TopUpRefund) (razorpay.Refund, error) {
	got, err := s.api.CreateRefund(ctx, *t.ProviderPaymentID, r.AmountMicros/microsPerPaisa, r.ID)
	var refused *razorpay.RefusedError
	if !errors.As(err, &refused) {
		return got, err
	}
	existing, lookErr := s.api.PaymentRefunds(ctx, *t.ProviderPaymentID)
	if lookErr != nil {
		return got, lookErr
	}
	for _, e := range existing {
		if e.Receipt == r.ID {
			return e, nil
		}
	}
	return got, refused
}

// fail puts the money of a refused refund back in the wallet.
func (s *Service) fail(ctx context.Context, r store.TopUpRefund, reason string) error {
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		cur, err := q.LockTopUpRefund(ctx, r.ID)
		if err != nil {
			return fmt.Errorf("payment: lock refund: %w", err)
		}
		if cur.Status != statusPending {
			return nil
		}
		if err := ledger.ReverseRefund(ctx, tx, r.ProjectID, r.AmountMicros, r.ID); err != nil {
			return err
		}
		if err := q.FinishTopUpRefund(ctx, store.FinishTopUpRefundParams{ID: r.ID, Status: statusFailed}); err != nil {
			return fmt.Errorf("payment: mark refund failed: %w", err)
		}
		return billing.Announce(ctx, q, r.ProjectID, event.BalanceRefundReversed, "refund_reversal", r.ID)
	})
	if err == nil {
		s.log.ErrorContext(ctx, attention, "problem", "a refund was refused and its money is back in the wallet", "refund_id", r.ID, "top_up_id", r.TopUpID, "reason", reason)
	}
	return err
}

// Notice acts on a webhook whose signature has been checked. It only marks
// what to look at, so it is quick, and repeating it is harmless.
func (s *Service) Notice(ctx context.Context, e razorpay.Event) error {
	q := store.New(s.pool)
	switch e.Type {
	case "payment.authorized", "payment.captured", "order.paid":
		orderID := e.Payload.Payment.Entity.OrderID
		if orderID == "" {
			orderID = e.Payload.Order.Entity.ID
		}
		return q.CheckTopUpNow(ctx, orderID)
	case "refund.created", "refund.processed", "refund.failed":
		r := e.Payload.Refund.Entity
		ours, err := q.CheckTopUpRefundNow(ctx, store.CheckTopUpRefundNowParams{ID: r.Receipt, ProviderRefundID: &r.ID})
		if err != nil || ours > 0 || e.Type == "refund.failed" {
			return err
		}
		return s.suspend(ctx, r.PaymentID, "a payment was refunded outside Twixt, so the wallet still holds the money", r.ID)
	case "payment.dispute.created":
		d := e.Payload.Dispute.Entity
		return s.suspend(ctx, d.PaymentID, "a customer disputed a payment", d.ID)
	}
	return nil
}

// suspend stops a project's live sending when money it is spending has
// been, or may be, taken back. A person decides what happens next.
func (s *Service) suspend(ctx context.Context, paymentID, problem, subject string) error {
	q := store.New(s.pool)
	t, err := q.GetTopUpByPayment(ctx, &paymentID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil // another application's payment
	}
	if err != nil {
		return fmt.Errorf("payment: find payment: %w", err)
	}
	if _, err := billing.Suspend(ctx, s.pool, t.ProjectID, billing.SuspendedPayment); err != nil {
		return fmt.Errorf("payment: suspend project: %w", err)
	}
	s.log.ErrorContext(ctx, attention, "problem", problem+"; live sending is suspended", "project_id", t.ProjectID, "top_up_id", t.ID, "payment_id", paymentID, "subject", subject)
	return nil
}

func interval(d time.Duration) pgtype.Interval {
	return pgtype.Interval{Microseconds: d.Microseconds(), Valid: true}
}
