package payment

import (
	"context"
	"errors"
	"time"

	"github.com/jackedengineer/twixt/internal/store"
)

const (
	// lease is how long a claimed row is hidden from other workers. A
	// batch is worked through one at a time, and each row takes at most
	// two or three provider calls of ten seconds.
	lease = 10 * time.Minute
	batch = 10
	// watchFor is how long an unpaid order is asked about. A webhook can
	// still bring it back afterwards.
	watchFor = 72 * time.Hour
)

// nextTopUpCheck is how long to wait after a top-up has been checked n
// times. Webhooks normally arrive long before; this is for the ones that
// do not.
func nextTopUpCheck(n int32) time.Duration {
	return backoff(n, 2*time.Minute, 5*time.Minute, 15*time.Minute, time.Hour, 6*time.Hour)
}

// nextRefundCheck is the same for a refund, which is first looked at the
// moment it is made, so n starts at 1.
func nextRefundCheck(n int32) time.Duration {
	return backoff(n-1, time.Minute, 5*time.Minute, 30*time.Minute, 2*time.Hour, 6*time.Hour)
}

func backoff(n int32, delays ...time.Duration) time.Duration {
	return delays[min(max(int(n), 0), len(delays)-1)]
}

// RunOnce looks at every top-up and refund that is due and reports how many
// it handled.
func (s *Service) RunOnce(ctx context.Context) (int, error) {
	q := store.New(s.pool)
	topUps, err := q.ClaimDueTopUps(ctx, store.ClaimDueTopUpsParams{Lease: interval(lease), Batch: batch})
	if err != nil {
		return 0, err
	}
	var errs []error
	for _, t := range topUps {
		got, err := s.settle(ctx, t)
		if err != nil {
			errs = append(errs, err)
		}
		switch {
		case got.Status == statusPaid:
		case err == nil && time.Since(t.CreatedAt) > watchFor:
			errs = append(errs, q.ExpireTopUp(ctx, store.ExpireTopUpParams{ID: t.ID, Claimed: t.NextCheckAt}))
		default:
			errs = append(errs, q.RescheduleTopUp(ctx, store.RescheduleTopUpParams{ID: t.ID, Claimed: t.NextCheckAt, CheckIn: interval(nextTopUpCheck(t.Checks))}))
		}
	}
	refunds, err := q.ClaimDueTopUpRefunds(ctx, store.ClaimDueTopUpRefundsParams{Lease: interval(lease), Batch: batch})
	if err != nil {
		return len(topUps), errors.Join(append(errs, err)...)
	}
	for _, r := range refunds {
		// Rescheduling does nothing to a refund that has just finished.
		errs = append(errs, s.advance(ctx, r),
			q.RescheduleTopUpRefund(ctx, store.RescheduleTopUpRefundParams{ID: r.ID, Claimed: r.NextCheckAt, CheckIn: interval(nextRefundCheck(r.Checks))}))
	}
	return len(topUps) + len(refunds), errors.Join(errs...)
}

// Run calls RunOnce every interval until ctx is done. It has a loop of its
// own so that a slow provider never holds up verification codes.
func (s *Service) Run(ctx context.Context, every time.Duration) {
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		if _, err := s.RunOnce(ctx); err != nil && ctx.Err() == nil {
			s.log.ErrorContext(ctx, "payment run failed", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
