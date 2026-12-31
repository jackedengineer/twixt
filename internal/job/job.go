// Package job runs the worker's background jobs. Each has a loop of its
// own, so one that is slow or stuck holds up nothing else: a webhook
// endpoint that never answers must not delay somebody's verification code.
package job

import (
	"context"
	"log/slog"
	"sync"
	"time"
)

// Job is one kind of background work.
type Job struct {
	// Name says what the job does, for the log.
	Name string
	// Run does one round and reports how many things it handled. A round
	// that handled any is followed by another at once, so a queue is worked
	// through as fast as the job can go and not one batch per Every.
	Run func(context.Context) (int, error)
	// Every is how long to wait after a round that found nothing to do, or
	// that failed.
	Every time.Duration
	// Workers is how many loops run the job side by side. Zero means one.
	Workers int
}

// Run runs every job until ctx is done, and returns once the rounds that
// were under way have finished. A round that fails is logged and tried
// again after Every: a worker that stopped on a passing database error
// would do nothing at all.
func Run(ctx context.Context, log *slog.Logger, jobs ...Job) {
	var running sync.WaitGroup
	for _, j := range jobs {
		for range max(j.Workers, 1) {
			running.Go(func() { loop(ctx, log, j) })
		}
	}
	running.Wait()
}

func loop(ctx context.Context, log *slog.Logger, j Job) {
	for ctx.Err() == nil {
		n, err := j.Run(ctx)
		if err != nil && ctx.Err() == nil {
			log.ErrorContext(ctx, "worker job failed", "job", j.Name, "error", err)
		}
		if err == nil && n > 0 {
			continue
		}
		select {
		case <-ctx.Done():
		case <-time.After(j.Every):
		}
	}
}
