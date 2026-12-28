package cleanup

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Dharshan2208/judex/internal/models"
	"github.com/Dharshan2208/judex/internal/store"
	"github.com/Dharshan2208/judex/tests"
)

func TestStartCleansExpiredJobsAndStopsOnCancel(t *testing.T) {
	_, client := tests.NewMiniRedisClient(t)
	s := store.NewRedisStore(client)

	now := time.Now()
	if err := s.Add(context.Background(), &models.Job{
		ID:          "expired",
		Status:      "completed",
		CreatedAt:   now.Add(-2 * time.Hour),
		CompletedAt: now.Add(-2 * time.Hour),
	}); err != nil {
		t.Fatalf("seed expired job: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	done := Start(ctx, s, 30*time.Minute, 10*time.Millisecond)

	deadline := time.After(2 * time.Second)
	for {
		if _, err := s.Get(context.Background(), "expired"); errors.Is(err, store.ErrNotFound) {
			break
		}
		select {
		case <-deadline:
			t.Fatalf("timed out waiting for cleanup loop to remove expired job")
		case <-time.After(10 * time.Millisecond):
		}
	}

	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatalf("cleanup loop did not stop after context cancellation")
	}
}
