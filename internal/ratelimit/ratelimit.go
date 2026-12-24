// Package ratelimit bounds how fast one caller can use the service.
//
// Limits are token buckets held in memory, one per caller. A bucket holds
// up to Burst tokens and refills at Rate tokens a second; a request takes
// one. Memory is the right place while one API server runs: a check costs
// no database round trip, and a restart forgetting the buckets only lets a
// caller start with a full one. Each server keeps its own buckets, so
// behind N servers a caller can reach N times the configured rate. Move
// the buckets to shared storage before that matters.
package ratelimit

import (
	"math"
	"sync"
	"time"
)

// Limit is a bucket's shape.
type Limit struct {
	// Rate is how many requests a second are allowed over time.
	Rate float64
	// Burst is how many requests may arrive at once.
	Burst int
}

// Decision is the outcome of one request against a bucket.
type Decision struct {
	Allowed bool
	// Limit is the bucket's size and Remaining what is left in it.
	Limit, Remaining int
	// Reset is how long until the bucket is full again.
	Reset time.Duration
	// RetryAfter is how long until one request would be allowed. Zero
	// when this one was.
	RetryAfter time.Duration
}

type bucket struct {
	tokens float64
	seen   time.Time
}

// Limiter holds one bucket per key.
type Limiter struct {
	limit Limit
	now   func() time.Time

	mu      sync.Mutex
	buckets map[string]*bucket
	swept   time.Time
}

// New returns a limiter whose buckets all have the given shape.
func New(l Limit) *Limiter {
	return &Limiter{limit: l, now: time.Now, buckets: map[string]*bucket{}}
}

// Allow takes one token from the key's bucket if it has one.
func (l *Limiter) Allow(key string) Decision {
	l.mu.Lock()
	defer l.mu.Unlock()
	b, now := l.refill(key)
	d := Decision{Limit: l.limit.Burst}
	if b.tokens >= 1 {
		b.tokens--
		d.Allowed = true
	} else {
		d.RetryAfter = l.wait(1 - b.tokens)
	}
	d.Remaining = int(b.tokens)
	d.Reset = l.wait(float64(l.limit.Burst) - b.tokens)
	l.sweep(now)
	return d
}

// Exhausted reports whether the key's bucket is empty, without taking from
// it, and how long until it is not.
func (l *Limiter) Exhausted(key string) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	b, _ := l.refill(key)
	if b.tokens >= 1 {
		return false, 0
	}
	return true, l.wait(1 - b.tokens)
}

// refill brings the key's bucket up to date. The caller holds the lock.
func (l *Limiter) refill(key string) (*bucket, time.Time) {
	now := l.now()
	b, ok := l.buckets[key]
	if !ok {
		b = &bucket{tokens: float64(l.limit.Burst), seen: now}
		l.buckets[key] = b
		return b, now
	}
	b.tokens = math.Min(float64(l.limit.Burst), b.tokens+now.Sub(b.seen).Seconds()*l.limit.Rate)
	b.seen = now
	return b, now
}

func (l *Limiter) wait(tokens float64) time.Duration {
	if tokens <= 0 {
		return 0
	}
	return time.Duration(tokens / l.limit.Rate * float64(time.Second))
}

// sweep forgets buckets that have been idle long enough to be full, which
// is the same as never having existed. It keeps memory bounded by the
// number of recently active callers. The caller holds the lock.
func (l *Limiter) sweep(now time.Time) {
	full := l.wait(float64(l.limit.Burst))
	if now.Sub(l.swept) < full+time.Minute {
		return
	}
	l.swept = now
	for key, b := range l.buckets {
		if now.Sub(b.seen) > full {
			delete(l.buckets, key)
		}
	}
}
