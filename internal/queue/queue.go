package queue

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/Dharshan2208/judex/internal/logutil"
	"github.com/Dharshan2208/judex/internal/models"
	"github.com/Dharshan2208/judex/internal/store"
	"github.com/redis/go-redis/v9"
)

const (
	pendingJobsQueue    = "pending_jobs"
	processingJobsQueue = "processing_jobs"
)

var tryPushScript = redis.NewScript(`
	local pending = redis.call("LLEN", KEYS[1])
	local running = redis.call("LLEN", KEYS[2])
	if pending + running >= tonumber(ARGV[1]) then
		return 0
	end
	redis.call("LPUSH", KEYS[1], ARGV[2])
	return 1
`)

var requeueScript = redis.NewScript(`
	local removed = redis.call("LREM", KEYS[1], 1, ARGV[1])
	if removed == 0 then
		return 0
	end
	redis.call("LPUSH", KEYS[2], ARGV[1])
	return 1
`)

type JobRepository interface {
	Get(ctx context.Context, id string) (*models.Job, error)
	Update(ctx context.Context, job *models.Job) error
}

// here raw is the original redis json
// we need raw to remove the exact value from processing_jobs
type ClaimedJob struct {
	Job *models.Job
	Raw string
}

type Queue struct {
	Client   *redis.Client
	Pending  string
	Running  string
	Capacity int64
}

func NewQueue(client *redis.Client, size int64) *Queue {
	logutil.Info(context.Background(), "creating job queue",
		"size", size,
	)

	return &Queue{
		Client:   client,
		Pending:  pendingJobsQueue,
		Running:  processingJobsQueue,
		Capacity: size,
	}
}

// TryPush attempts to atomically push a job onto the pending queue if capacity permits.
func (q *Queue) TryPush(ctx context.Context, job *models.Job) (bool, error) {
	data, err := json.Marshal(job)
	if err != nil {
		logutil.Error(ctx, "queue: marshal failed",
			"job_id", job.ID,
			"error", err,
		)
		return false, fmt.Errorf("marshal job %s: %w", job.ID, err)
	}

	pushed, err := tryPushScript.Run(
		ctx,
		q.Client,
		[]string{q.Pending, q.Running},
		q.Capacity,
		string(data),
	).Int()
	if err != nil {
		logutil.Error(ctx, "queue: atomic push failed",
			"job_id", job.ID,
			"error", err,
		)
		return false, fmt.Errorf("push job %s: %w", job.ID, err)
	}

	if pushed == 0 {
		logutil.Warn(ctx, "queue: full, rejecting job",
			"job_id", job.ID,
			"capacity", q.Capacity,
		)
		return false, nil
	}

	logutil.Info(ctx, "queue: job pushed",
		"job_id", job.ID,
		"status", job.Status,
		"language", job.Language,
	)
	return true, nil
}

func (q *Queue) Claim(ctx context.Context) *ClaimedJob {
	for {
		if ctx.Err() != nil {
			return nil
		}

		raw, err := q.Client.BLMove(ctx, q.Pending, q.Running, "RIGHT", "LEFT", time.Second).Result()
		if err != nil {
			if errors.Is(err, redis.Nil) {
				continue
			}
			if ctx.Err() != nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				logutil.Debug(ctx, "queue: claim cancelled",
					"error", err,
				)
				return nil
			}
			logutil.Error(ctx, "queue: claim failed",
				"error", err,
			)
			select {
			case <-ctx.Done():
				return nil
			case <-time.After(time.Second):
			}
			continue
		}

		var job models.Job
		if err := json.Unmarshal([]byte(raw), &job); err != nil {
			logutil.Error(ctx, "queue: unmarshal failed on claimed job",
				"raw_data_len", len(raw),
				"error", err,
			)
			if lremErr := q.Client.LRem(ctx, q.Running, 1, raw).Err(); lremErr != nil {
				logutil.Error(ctx, "queue: failed removing malformed job from processing",
					"error", lremErr,
				)
			}
			continue
		}

		logutil.Info(ctx, "queue: job claimed",
			"job_id", job.ID,
			"language", job.Language,
		)

		return &ClaimedJob{
			Job: &job,
			Raw: raw,
		}
	}
}

func (q *Queue) Ack(ctx context.Context, raw string) error {
	removed, err := q.Client.LRem(ctx, q.Running, 1, raw).Result()
	if err != nil {
		logutil.Error(ctx, "queue: ack failed",
			"error", err,
		)
		return fmt.Errorf("ack job: %w", err)
	}

	if removed == 0 {
		logutil.Warn(ctx, "queue: ack warning — job not in processing queue",
			"raw_data_len", len(raw),
		)
	} else {
		logutil.Debug(ctx, "queue: job acknowledged",
			"raw_data_len", len(raw),
			"removed", removed,
		)
	}
	return nil
}

// Len returns the number of jobs in the pending queue.
func (q *Queue) Len(ctx context.Context) (int64, error) {
	length, err := q.Client.LLen(ctx, q.Pending).Result()
	if err != nil {
		logutil.Error(ctx, "queue: failed to get pending length",
			"error", err,
		)
		return 0, fmt.Errorf("get pending length: %w", err)
	}
	return length, nil
}

func (q *Queue) Cap() int64 {
	return q.Capacity
}

func (q *Queue) ProcessingLen(ctx context.Context) (int64, error) {
	length, err := q.Client.LLen(ctx, q.Running).Result()
	if err != nil {
		logutil.Error(ctx, "queue: failed to get processing length",
			"error", err,
		)
		return 0, fmt.Errorf("get processing length: %w", err)
	}
	return length, nil
}

// StartRecovery launches a background goroutine that periodically checks for
// stuck jobs (in processing for longer than timeout) and re-queues them.
func (q *Queue) StartRecovery(ctx context.Context, s JobRepository, timeout time.Duration, interval ...time.Duration) <-chan struct{} {
	tickInterval := time.Minute
	if len(interval) > 0 && interval[0] > 0 {
		tickInterval = interval[0]
	}

	logutil.Info(ctx, "queue: starting recovery",
		"timeout", timeout,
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
				q.recoverStuck(ctx, s, timeout)
			}
		}
	}()
	return done
}

func (q *Queue) recoverStuck(ctx context.Context, s JobRepository, timeout time.Duration) {
	logutil.Debug(ctx, "queue: running stuck job recovery",
		"timeout", timeout,
	)

	items, err := q.Client.LRange(ctx, q.Running, 0, -1).Result()
	if err != nil {
		logutil.Error(ctx, "queue: recovery scan failed",
			"error", err,
		)
		return
	}

	now := time.Now()

	for _, raw := range items {
		var queuedJob models.Job

		if err := json.Unmarshal([]byte(raw), &queuedJob); err != nil {
			logutil.Error(ctx, "queue: recovery unmarshal failed",
				"raw_data_len", len(raw),
				"error", err,
			)
			if lremErr := q.Client.LRem(ctx, q.Running, 1, raw).Err(); lremErr != nil {
				logutil.Error(ctx, "queue: recovery failed removing malformed job",
					"error", lremErr,
				)
			}
			continue
		}

		storedJob, err := s.Get(ctx, queuedJob.ID)
		if errors.Is(err, store.ErrNotFound) {
			logutil.Warn(ctx, "queue: recovery — job not in store, removing",
				"job_id", queuedJob.ID,
			)
			if lremErr := q.Client.LRem(ctx, q.Running, 1, raw).Err(); lremErr != nil {
				logutil.Error(ctx, "queue: recovery failed removing missing job",
					"job_id", queuedJob.ID,
					"error", lremErr,
				)
			}
			continue
		}
		if err != nil {
			logutil.Error(ctx, "queue: recovery store lookup failed",
				"job_id", queuedJob.ID,
				"error", err,
			)
			continue
		}

		if storedJob.Status != "running" {
			logutil.Debug(ctx, "queue: recovery — job not running, skipping",
				"job_id", storedJob.ID,
				"current_status", storedJob.Status,
			)
			continue
		}

		if now.Sub(storedJob.ClaimedAt) < timeout {
			logutil.Debug(ctx, "queue: recovery — job not yet timed out, skipping",
				"job_id", storedJob.ID,
				"claimed_at", storedJob.ClaimedAt,
				"timeout", timeout,
			)
			continue
		}

		storedJob.Status = "pending"
		storedJob.ClaimedAt = time.Time{}
		if err := s.Update(ctx, storedJob); err != nil {
			logutil.Error(ctx, "queue: recovery store update failed",
				"job_id", storedJob.ID,
				"error", err,
			)
			continue
		}

		requeued, err := requeueScript.Run(ctx, q.Client, []string{q.Running, q.Pending}, raw).Int()
		if err != nil {
			logutil.Error(ctx, "queue: recovery atomic requeue failed",
				"job_id", queuedJob.ID,
				"error", err,
			)
			continue
		}

		if requeued == 0 {
			logutil.Warn(ctx, "queue: recovery — job already gone from processing",
				"job_id", queuedJob.ID,
			)
			continue
		}

		logutil.Info(ctx, "queue: recovered and requeued stuck job",
			"job_id", queuedJob.ID,
		)
	}
}
