package queue

import (
	"context"
	"sync"
	"testing"

	"github.com/Dharshan2208/judex/tests"
)

func TestStatsSnapshotConcurrentAcrossInstances(t *testing.T) {
	mr, client := tests.NewMiniRedisClient(t)
	apiStats := NewStats(client)
	workerStats := NewStats(client)
	ctx := context.Background()

	const workers = 10
	const loops = 50

	var wg sync.WaitGroup
	wg.Add(workers)
	for range workers {
		go func() {
			defer wg.Done()
			for j := range loops {
				if err := apiStats.IncSubmitted(ctx); err != nil {
					t.Errorf("inc submitted: %v", err)
				}
				if j%2 == 0 {
					if err := workerStats.IncCompleted(ctx); err != nil {
						t.Errorf("inc completed: %v", err)
					}
				} else {
					if err := workerStats.IncFailed(ctx); err != nil {
						t.Errorf("inc failed: %v", err)
					}
				}
			}
		}()
	}
	wg.Wait()

	sub, comp, fail, err := apiStats.Snapshot(ctx)
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	if sub != workers*loops {
		t.Fatalf("unexpected submitted count %d", sub)
	}
	if comp+fail != sub {
		t.Fatalf("completed+failed mismatch: %d + %d != %d", comp, fail, sub)
	}

	mr.Close()
	if _, _, _, err := apiStats.Snapshot(ctx); err == nil {
		t.Fatalf("expected error when redis closed")
	}
}
