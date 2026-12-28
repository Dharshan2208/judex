package cleanup

import (
	"context"
	"time"

	"github.com/Dharshan2208/judex/internal/logutil"
)

type Cleaner interface {
	Cleanup(ctx context.Context, ttl time.Duration) (int, error)
}

func Start(ctx context.Context, s Cleaner, ttl time.Duration, interval ...time.Duration) <-chan struct{} {
	tickInterval := time.Minute
	if len(interval) > 0 && interval[0] > 0 {
		tickInterval = interval[0]
	}

	logutil.Info(ctx, "cleanup started",
		"ttl", ttl,
		"interval", tickInterval,
	)

	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(tickInterval)
		defer ticker.Stop()

		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				removed, err := s.Cleanup(ctx, ttl)
				if err != nil {
					logutil.Error(ctx, "cleanup failed",
						"error", err,
					)
					continue
				}

				if removed > 0 {
					logutil.Info(ctx, "cleanup completed",
						"removed_jobs", removed,
					)
				} else {
					logutil.Debug(ctx, "cleanup ran, no jobs removed",
						"ttl", ttl,
					)
				}
			}
		}
	}()
	return done
}
