package job_test

import (
	"context"
	"errors"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackedengineer/twixt/internal/job"
)

var quiet = slog.New(slog.DiscardHandler)

// run starts the jobs and returns a function that stops them and waits.
func run(t *testing.T, jobs ...job.Job) (stop func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		job.Run(ctx, quiet, jobs...)
		close(done)
	}()
	return func() {
		cancel()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("the jobs did not stop")
		}
	}
}

// eventually waits for ok to become true.
func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatal(what)
}

func TestAStuckJobDoesNotHoldUpAnother(t *testing.T) {
	var rounds atomic.Int64
	stuck := job.Job{Name: "stuck", Every: time.Millisecond, Run: func(ctx context.Context) (int, error) {
		<-ctx.Done()
		return 0, nil
	}}
	quick := job.Job{Name: "quick", Every: time.Millisecond, Run: func(context.Context) (int, error) {
		rounds.Add(1)
		return 0, nil
	}}
	stop := run(t, stuck, quick)
	defer stop()
	eventually(t, "the quick job waited for the stuck one", func() bool { return rounds.Load() >= 3 })
}

func TestAQueueIsWorkedThroughWithoutWaiting(t *testing.T) {
	var left atomic.Int64
	left.Store(200)
	// One item a round, and an hour between rounds that find nothing: the
	// queue only empties if a round that found work is followed at once.
	drain := job.Job{Name: "drain", Every: time.Hour, Run: func(context.Context) (int, error) {
		if left.Load() == 0 {
			return 0, nil
		}
		left.Add(-1)
		return 1, nil
	}}
	stop := run(t, drain)
	defer stop()
	eventually(t, "the queue was not emptied", func() bool { return left.Load() == 0 })
}

func TestAFailedRoundWaitsBeforeTheNext(t *testing.T) {
	var rounds atomic.Int64
	failing := job.Job{Name: "failing", Every: time.Hour, Run: func(context.Context) (int, error) {
		rounds.Add(1)
		return 1, errors.New("the database is away")
	}}
	stop := run(t, failing)
	eventually(t, "the job never ran", func() bool { return rounds.Load() == 1 })
	time.Sleep(20 * time.Millisecond)
	stop()
	if n := rounds.Load(); n != 1 {
		t.Fatalf("a failing job ran %d rounds without waiting", n)
	}
}

func TestSeveralWorkersShareAJob(t *testing.T) {
	var inside, most atomic.Int64
	release := make(chan struct{})
	shared := job.Job{Name: "shared", Every: time.Millisecond, Workers: 4, Run: func(ctx context.Context) (int, error) {
		n := inside.Add(1)
		defer inside.Add(-1)
		for {
			if m := most.Load(); n <= m || most.CompareAndSwap(m, n) {
				break
			}
		}
		select {
		case <-release:
		case <-ctx.Done():
		}
		return 0, nil
	}}
	stop := run(t, shared)
	eventually(t, "four workers never ran side by side", func() bool { return most.Load() == 4 })
	close(release)
	stop()
}
