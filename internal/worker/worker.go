package worker

import (
	"context"
	"time"

	"github.com/Dharshan2208/judex/internal/executor"
	"github.com/Dharshan2208/judex/internal/logutil"
	"github.com/Dharshan2208/judex/internal/models"
	"github.com/Dharshan2208/judex/internal/queue"
	"github.com/Dharshan2208/judex/internal/sandbox"
)

const persistTimeout = 5 * time.Second

type JobQueue interface {
	Claim(ctx context.Context) *queue.ClaimedJob
	Ack(ctx context.Context, raw string) error
}

type JobStore interface {
	Update(ctx context.Context, job *models.Job) error
}

type JobStats interface {
	IncCompleted(ctx context.Context) error
	IncFailed(ctx context.Context) error
}

type ContainerPool interface {
	Acquire(ctx context.Context, lang string) (*sandbox.WarmContainer, error)
	Release(ctx context.Context, container *sandbox.WarmContainer)
	UploadCode(ctx context.Context, container *sandbox.WarmContainer, filename, content string) error
	Execute(ctx context.Context, container *sandbox.WarmContainer, command []string) sandbox.Result
}

type containerRunner struct {
	pool      ContainerPool
	container *sandbox.WarmContainer
}

func (r containerRunner) Execute(ctx context.Context, command []string) sandbox.Result {
	return r.pool.Execute(ctx, r.container, command)
}

type Worker struct {
	ID          int
	Queue       JobQueue
	Store       JobStore
	Stats       JobStats
	PoolManager ContainerPool
	JobTimeout  time.Duration
}

func NewWorker(id int, q JobQueue, s JobStore, stats JobStats, pm ContainerPool, jobTimeout ...time.Duration) *Worker {
	timeout := 30 * time.Second
	if len(jobTimeout) > 0 && jobTimeout[0] > 0 {
		timeout = jobTimeout[0]
	}
	return &Worker{
		ID:          id,
		Queue:       q,
		Store:       s,
		Stats:       stats,
		PoolManager: pm,
		JobTimeout:  timeout,
	}
}

func (w *Worker) Start(ctx context.Context) {
	logutil.Info(ctx, "worker started",
		"worker_id", w.ID,
	)

	for {
		if ctx.Err() != nil {
			logutil.Info(ctx, "worker stopping",
				"worker_id", w.ID,
			)
			return
		}

		claimed := w.Queue.Claim(ctx)
		if claimed == nil {
			if ctx.Err() != nil {
				logutil.Info(ctx, "worker stopping",
					"worker_id", w.ID,
				)
				return
			}
			logutil.Debug(ctx, "worker: no job claimed, retrying",
				"worker_id", w.ID,
			)
			continue
		}
		logutil.Debug(ctx, "worker: job claimed",
			"worker_id", w.ID,
			"job_id", claimed.Job.ID,
			"language", claimed.Job.Language,
		)

		w.Process(ctx, claimed.Job)

		ackCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), persistTimeout)
		if err := w.Queue.Ack(ackCtx, claimed.Raw); err != nil {
			logutil.Error(ackCtx, "worker: failed to acknowledge job",
				"worker_id", w.ID,
				"job_id", claimed.Job.ID,
				"error", err,
			)
		} else {
			logutil.Debug(ackCtx, "worker: job acknowledged",
				"worker_id", w.ID,
				"job_id", claimed.Job.ID,
			)
		}
		cancel()
	}
}

func (w *Worker) Process(parentCtx context.Context, job *models.Job) {
	processingStartTime := time.Now()

	logutil.Info(parentCtx, "worker: job processing started",
		"worker_id", w.ID,
		"job_id", job.ID,
		"language", job.Language,
	)

	job.Status = "running"
	job.ClaimedAt = time.Now()
	w.persistUpdate(parentCtx, job, "running")

	timeout := w.JobTimeout
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	ctx, cancel := context.WithTimeout(parentCtx, timeout)
	defer cancel()

	filename, execLang := w.getExecutor(job.Language)
	if execLang == nil {
		logutil.Warn(ctx, "worker: unsupported language",
			"language", job.Language,
			"job_id", job.ID,
		)
		w.failJob(ctx, job, "unsupported language")
		return
	}

	logutil.Debug(ctx, "worker: acquiring warm container",
		"worker_id", w.ID,
		"job_id", job.ID,
		"language", job.Language,
	)
	warmContainer, err := w.PoolManager.Acquire(ctx, job.Language)
	if err != nil {
		logutil.Error(ctx, "worker: failed to acquire container",
			"worker_id", w.ID,
			"job_id", job.ID,
			"error", err,
		)
		w.failJob(ctx, job, "internal_error")
		return
	}
	logutil.Info(ctx, "worker: container acquired",
		"worker_id", w.ID,
		"job_id", job.ID,
		"container_id", warmContainer.ID,
		"language", job.Language,
	)

	defer func() {
		releaseCtx, releaseCancel := context.WithTimeout(context.WithoutCancel(parentCtx), persistTimeout*2)
		defer releaseCancel()
		logutil.Debug(releaseCtx, "worker: releasing container",
			"worker_id", w.ID,
			"job_id", job.ID,
			"container_id", warmContainer.ID,
		)
		w.PoolManager.Release(releaseCtx, warmContainer)
		logutil.Info(releaseCtx, "worker: container released",
			"worker_id", w.ID,
			"job_id", job.ID,
			"container_id", warmContainer.ID,
		)
	}()

	logutil.Debug(ctx, "worker: uploading code",
		"worker_id", w.ID,
		"job_id", job.ID,
		"container_id", warmContainer.ID,
		"filename", filename,
	)
	if err := w.PoolManager.UploadCode(ctx, warmContainer, filename, job.Code); err != nil {
		logutil.Error(ctx, "worker: code upload failed",
			"worker_id", w.ID,
			"job_id", job.ID,
			"error", err,
		)
		w.failJob(ctx, job, "internal_error")
		return
	}
	logutil.Debug(ctx, "worker: code uploaded",
		"worker_id", w.ID,
		"job_id", job.ID,
		"container_id", warmContainer.ID,
	)

	result := execLang.Execute(ctx, containerRunner{pool: w.PoolManager, container: warmContainer})

	job.Result = models.RunResponse{
		Stdout:        result.Stdout,
		Stderr:        result.Stderr,
		Status:        result.Status,
		Language:      job.Language,
		ExecutionTime: result.ExecutionTime,
	}

	persistCtx, persistCancel := context.WithTimeout(context.WithoutCancel(parentCtx), persistTimeout)
	defer persistCancel()

	if result.Status == "success" {
		job.Status = "completed"
		if err := w.Stats.IncCompleted(persistCtx); err != nil {
			logutil.Error(persistCtx, "worker: failed to increment completed stat",
				"worker_id", w.ID,
				"job_id", job.ID,
				"error", err,
			)
		}
	} else {
		job.Status = result.Status
		if err := w.Stats.IncFailed(persistCtx); err != nil {
			logutil.Error(persistCtx, "worker: failed to increment failed stat",
				"worker_id", w.ID,
				"job_id", job.ID,
				"error", err,
			)
		}
	}

	job.CompletedAt = time.Now()
	if err := w.Store.Update(persistCtx, job); err != nil {
		logutil.Error(persistCtx, "worker: failed to persist job result",
			"worker_id", w.ID,
			"job_id", job.ID,
			"error", err,
		)
	}

	logutil.Info(persistCtx, "worker: job finished",
		"worker_id", w.ID,
		"job_id", job.ID,
		"status", job.Status,
		"language", job.Language,
		"container_id", warmContainer.ID,
		"total_duration", time.Since(processingStartTime).Milliseconds(),
		"exec_time_ms", result.ExecutionTime,
	)
}

func (w *Worker) persistUpdate(parentCtx context.Context, job *models.Job, stage string) {
	persistCtx, cancel := context.WithTimeout(context.WithoutCancel(parentCtx), persistTimeout)
	defer cancel()
	if err := w.Store.Update(persistCtx, job); err != nil {
		logutil.Error(persistCtx, "worker: failed to persist job status",
			"worker_id", w.ID,
			"job_id", job.ID,
			"stage", stage,
			"error", err,
		)
	}
}

func (w *Worker) failJob(ctx context.Context, job *models.Job, status string) {
	persistCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), persistTimeout)
	defer cancel()

	logutil.Error(persistCtx, "worker: job failed",
		"worker_id", w.ID,
		"job_id", job.ID,
		"language", job.Language,
		"status", status,
	)
	job.Status = status
	job.CompletedAt = time.Now()
	if err := w.Store.Update(persistCtx, job); err != nil {
		logutil.Error(persistCtx, "worker: failed to persist failure status",
			"worker_id", w.ID,
			"job_id", job.ID,
			"error", err,
		)
	}
	if err := w.Stats.IncFailed(persistCtx); err != nil {
		logutil.Error(persistCtx, "worker: failed to increment failed stat",
			"worker_id", w.ID,
			"job_id", job.ID,
			"error", err,
		)
	}
}

func (w *Worker) getExecutor(lang string) (string, executor.Executor) {
	switch lang {
	case "python":
		return "main.py", executor.PythonExecutor{}
	case "java":
		return "Main.java", executor.JavaExecutor{}
	case "go":
		return "main.go", executor.GoExecutor{}
	case "cpp":
		return "main.cpp", executor.CppExecutor{}
	case "c":
		return "main.c", executor.CExecutor{}
	default:
		return "", nil
	}
}
