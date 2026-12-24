package ratelimit

import (
	"sync"
	"testing"
	"time"
)

func at(l *Limiter, t *time.Time) { l.now = func() time.Time { return *t } }

func TestABucketAllowsItsBurstThenItsRate(t *testing.T) {
	now := time.Unix(1_000, 0)
	l := New(Limit{Rate: 2, Burst: 3})
	at(l, &now)

	for i := 3; i > 0; i-- {
		d := l.Allow("a")
		if !d.Allowed || d.Remaining != i-1 || d.Limit != 3 {
			t.Fatalf("request with %d left: %+v", i, d)
		}
	}
	d := l.Allow("a")
	if d.Allowed || d.RetryAfter != 500*time.Millisecond || d.Reset != 1500*time.Millisecond {
		t.Fatalf("over the burst: %+v", d)
	}
	if out, wait := l.Exhausted("a"); !out || wait != 500*time.Millisecond {
		t.Fatalf("Exhausted = %v, %v", out, wait)
	}

	// Another caller is unaffected.
	if !l.Allow("b").Allowed {
		t.Fatal("one caller's use counted against another")
	}

	// Half a second buys one request, and no more.
	now = now.Add(500 * time.Millisecond)
	if out, _ := l.Exhausted("a"); out {
		t.Fatal("still exhausted after the wait it was told")
	}
	if !l.Allow("a").Allowed || l.Allow("a").Allowed {
		t.Fatal("refill is not one token per half second")
	}

	// A long rest refills to the burst, not beyond it.
	now = now.Add(time.Hour)
	if d := l.Allow("a"); !d.Allowed || d.Remaining != 2 {
		t.Fatalf("after a long rest: %+v", d)
	}
}

func TestIdleBucketsAreForgotten(t *testing.T) {
	now := time.Unix(1_000, 0)
	l := New(Limit{Rate: 1, Burst: 2})
	at(l, &now)
	for _, k := range []string{"a", "b", "c"} {
		l.Allow(k)
	}
	now = now.Add(10 * time.Minute)
	l.Allow("d")
	if n := len(l.buckets); n != 1 {
		t.Fatalf("%d buckets kept, want only the active one", n)
	}
}

func TestConcurrentRequestsNeverExceedTheBurst(t *testing.T) {
	now := time.Unix(1_000, 0)
	l := New(Limit{Rate: 1, Burst: 50})
	at(l, &now)
	var wg sync.WaitGroup
	var mu sync.Mutex
	allowed := 0
	for range 200 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if l.Allow("a").Allowed {
				mu.Lock()
				allowed++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if allowed != 50 {
		t.Fatalf("%d requests allowed at once, want 50", allowed)
	}
}
