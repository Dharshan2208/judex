package queue

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Dharshan2208/judex/internal/models"
	"github.com/Dharshan2208/judex/internal/store"
	"github.com/Dharshan2208/judex/tests"
)

func TestTryPushCapacityAtomic(t *testing.T) {
	_, client := tests.NewMiniRedisClient(t)
	q := NewQueue(client, 3)

	const callers = 12
	var wg sync.WaitGroup
	var accepted atomic.Int32
	wg.Add(callers)

	for i := range callers {
		go func(idx int) {
			defer wg.Done()
			ok, err := q.TryPush(context.Background(), tests.NewJob("j-"+strconv.Itoa(idx), "go", "pending"))
			if err != nil {
				t.Errorf("unexpected error: %v", err)
				return
			}
			if ok {
				accepted.Add(1)
			}
		}(i)
	}
	wg.Wait()

	if accepted.Load() != 3 {
		t.Fatalf("expected exactly 3 concurrent pushes accepted, got %d", accepted.Load())
	}
	qLen, err := q.Len(context.Background())
	if err != nil || qLen != 3 {
		t.Fatalf("expected queue len 3, got %d err=%v", qLen, err)
	}
}

func TestClaimAckFIFO(t *testing.T) {
	_, client := tests.NewMiniRedisClient(t)
	q := NewQueue(client, 10)

	if ok, err := q.TryPush(context.Background(), tests.NewJob("first", "python", "pending")); err != nil || !ok {
		t.Fatalf("push first: ok=%v err=%v", ok, err)
	}
	if ok, err := q.TryPush(context.Background(), tests.NewJob("second", "python", "pending")); err != nil || !ok {
		t.Fatalf("push second: ok=%v err=%v", ok, err)
	}

	ctx := context.Background()
	claimed1 := q.Claim(ctx)
	claimed2 := q.Claim(ctx)
	if claimed1.Job.ID != "first" || claimed2.Job.ID != "second" {
		t.Fatalf("expected fifo order, got %s then %s", claimed1.Job.ID, claimed2.Job.ID)
	}

	if err := q.Ack(ctx, claimed1.Raw); err != nil {
		t.Fatalf("ack 1: %v", err)
	}
	if err := q.Ack(ctx, claimed2.Raw); err != nil {
		t.Fatalf("ack 2: %v", err)
	}
	if got, err := q.ProcessingLen(ctx); err != nil || got != 0 {
		t.Fatalf("expected empty processing queue, got %d err=%v", got, err)
	}
}

func TestClaimStopsOnContextCancel(t *testing.T) {
	_, client := tests.NewMiniRedisClient(t)
	q := NewQueue(client, 10)

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()

	done := make(chan *ClaimedJob, 1)
	go func() {
		done <- q.Claim(ctx)
	}()

	select {
	case claimed := <-done:
		if claimed != nil {
			t.Fatalf("expected nil on cancelled claim, got %+v", claimed)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("Claim did not stop within 2s after context cancellation")
	}
}

func TestClaimSkipsInvalidPayload(t *testing.T) {
	_, client := tests.NewMiniRedisClient(t)
	q := NewQueue(client, 10)

	if err := client.LPush(context.Background(), q.Pending, `{"id":"good","language":"go","status":"pending","created_at":"2026-01-01T00:00:00Z","claimed_at":"0001-01-01T00:00:00Z","completed_at":"0001-01-01T00:00:00Z","result":{"stdout":"","stderr":"","status":"","language":"","execution_time_ms":0}}`).Err(); err != nil {
		t.Fatalf("seed good payload: %v", err)
	}
	if err := client.LPush(context.Background(), q.Pending, "bad-json").Err(); err != nil {
		t.Fatalf("seed bad payload: %v", err)
	}

	claimed := q.Claim(context.Background())
	if claimed == nil || claimed.Job.ID != "good" {
		t.Fatalf("expected valid payload to be claimed, got %+v", claimed)
	}
}

type failingRepo struct {
	err error
}

func (f failingRepo) Get(context.Context, string) (*models.Job, error) {
	return nil, f.err
}

func (f failingRepo) Update(context.Context, *models.Job) error {
	return f.err
}

func TestRecoverStuckRequeuesTimedOutRunningJob(t *testing.T) {
	_, client := tests.NewMiniRedisClient(t)
	q := NewQueue(client, 10)
	s := store.NewRedisStore(client)
	ctx := context.Background()

	job := &models.Job{
		ID:        "stuck-1",
		Language:  "go",
		Code:      "package main",
		Status:    "running",
		CreatedAt: time.Now().Add(-10 * time.Minute),
		ClaimedAt: time.Now().Add(-10 * time.Minute),
	}
	if err := s.Add(ctx, job); err != nil {
		t.Fatalf("add job: %v", err)
	}

	raw, err := json.Marshal(job)
	if err != nil {
		t.Fatalf("marshal job: %v", err)
	}
	if err := client.LPush(ctx, q.Running, raw).Err(); err != nil {
		t.Fatalf("seed running queue: %v", err)
	}

	q.recoverStuck(ctx, s, 2*time.Minute)

	if got, err := q.Len(ctx); err != nil || got != 1 {
		t.Fatalf("expected requeued pending job, got pending=%d err=%v", got, err)
	}
	if got, err := q.ProcessingLen(ctx); err != nil || got != 0 {
		t.Fatalf("expected running queue empty, got %d err=%v", got, err)
	}

	updated, err := s.Get(ctx, job.ID)
	if err != nil {
		t.Fatalf("expected job to remain in store: %v", err)
	}
	if updated.Status != "pending" {
		t.Fatalf("expected status pending after recovery, got %s", updated.Status)
	}
}

func TestRecoverStuckPreservesJobOnStoreError(t *testing.T) {
	_, client := tests.NewMiniRedisClient(t)
	q := NewQueue(client, 10)
	ctx := context.Background()

	job := &models.Job{
		ID:        "stuck-err",
		Language:  "go",
		Code:      "package main",
		Status:    "running",
		CreatedAt: time.Now().Add(-10 * time.Minute),
		ClaimedAt: time.Now().Add(-10 * time.Minute),
	}
	raw, _ := json.Marshal(job)
	if err := client.LPush(ctx, q.Running, raw).Err(); err != nil {
		t.Fatalf("seed running queue: %v", err)
	}

	q.recoverStuck(ctx, failingRepo{err: errors.New("redis timeout")}, 2*time.Minute)

	if got, err := q.ProcessingLen(ctx); err != nil || got != 1 {
		t.Fatalf("expected job preserved in processing queue on transient error, got %d err=%v", got, err)
	}
}

func TestTryPushWithMaxCapacity(t *testing.T) {
	_, client := tests.NewMiniRedisClient(t)
	q := NewQueue(client, int64(math.MaxInt))

	for i := range 25 {
		ok, err := q.TryPush(context.Background(), tests.NewJob("max-"+strconv.Itoa(i), "python", "pending"))
		if err != nil || !ok {
			t.Fatalf("expected push %d to succeed at max capacity: ok=%v err=%v", i, ok, err)
		}
	}
	qLen, err := q.Len(context.Background())
	if err != nil || qLen != 25 {
		t.Fatalf("expected queue len 25, got %d err=%v", qLen, err)
	}
}
