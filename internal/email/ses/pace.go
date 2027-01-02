package ses

import (
	"context"
	"sync"
	"time"
)

// pacer spaces sends evenly, so that no more than its rate leave in a
// second. SES refuses what arrives faster than the account's send rate,
// and a refused code is tried again seconds later, while somebody waits at
// a form for it. Waiting a fraction of a second here costs far less.
type pacer struct {
	gap time.Duration

	mu   sync.Mutex
	next time.Time
}

// newPacer returns a pacer that lets perSecond sends through a second, or
// nil, which lets everything through, when perSecond is not positive.
func newPacer(perSecond float64) *pacer {
	if perSecond <= 0 {
		return nil
	}
	return &pacer{gap: time.Duration(float64(time.Second) / perSecond)}
}

// wait returns when it is the caller's turn to send, or with ctx's error
// if that ends first. Turns are given in the order they are asked for.
func (p *pacer) wait(ctx context.Context) error {
	if p == nil {
		return nil
	}
	p.mu.Lock()
	now := time.Now()
	if p.next.Before(now) {
		p.next = now
	}
	turn := p.next
	p.next = turn.Add(p.gap)
	p.mu.Unlock()

	timer := time.NewTimer(time.Until(turn))
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
