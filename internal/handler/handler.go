package handler

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Dharshan2208/judex/internal/logutil"
	"github.com/Dharshan2208/judex/internal/models"
	"github.com/Dharshan2208/judex/internal/store"
)

const maxRequestBodyBytes = 64 << 10

type JobWriter interface {
	Add(ctx context.Context, job *models.Job) error
	Delete(ctx context.Context, id string) error
}

type JobReader interface {
	Get(ctx context.Context, id string) (*models.Job, error)
}

type JobEnqueuer interface {
	TryPush(ctx context.Context, job *models.Job) (bool, error)
}

type QueueInspector interface {
	Len(ctx context.Context) (int64, error)
	Cap() int64
}

type StatsCounter interface {
	IncSubmitted(ctx context.Context) error
	Snapshot(ctx context.Context) (submitted, completed, failed uint64, err error)
}

func writeJSON(ctx context.Context, w http.ResponseWriter, v any) {
	data, err := json.Marshal(v)
	if err != nil {
		logutil.Error(ctx, "json marshal failed", "error", err)
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if _, err := w.Write(data); err != nil {
		logutil.Error(ctx, "write response failed", "error", err)
	}
}

func SubmitHandler(s JobWriter, q JobEnqueuer, stats StatsCounter) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()

		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}

		r.Body = http.MaxBytesReader(w, r.Body, maxRequestBodyBytes)

		var req models.RunRequest
		dec := json.NewDecoder(r.Body)
		if err := dec.Decode(&req); err != nil {
			var maxBytesErr *http.MaxBytesError
			if errors.As(err, &maxBytesErr) {
				logutil.Warn(ctx, "submit: request body too large",
					"error", err,
				)
				http.Error(w, "request body too large", http.StatusRequestEntityTooLarge)
				return
			}
			logutil.Error(ctx, "submit: invalid request body",
				"error", err,
			)
			http.Error(w, "invalid request", http.StatusBadRequest)
			return
		}

		if err := dec.Decode(&struct{}{}); err != io.EOF {
			logutil.Error(ctx, "submit: trailing data in request body",
				"error", err,
			)
			http.Error(w, "invalid request", http.StatusBadRequest)
			return
		}

		req.Language = strings.TrimSpace(req.Language)
		if !models.IsSupportedLanguage(req.Language) {
			logutil.Warn(ctx, "submit: unsupported language",
				"language", req.Language,
			)
			http.Error(w, "unsupported language", http.StatusBadRequest)
			return
		}

		if strings.TrimSpace(req.Code) == "" {
			logutil.Warn(ctx, "submit: empty code")
			http.Error(w, "code must not be empty", http.StatusBadRequest)
			return
		}

		jobID := uuid.New().String()

		job := &models.Job{
			ID:        jobID,
			Language:  req.Language,
			Code:      req.Code,
			Status:    "pending",
			CreatedAt: time.Now(),
		}

		if err := s.Add(ctx, job); err != nil {
			logutil.Error(ctx, "submit: store add failed",
				"job_id", job.ID,
				"error", err,
			)
			http.Error(w, "internal server error", http.StatusInternalServerError)
			return
		}

		pushed, err := q.TryPush(ctx, job)
		if err != nil {
			if delErr := s.Delete(ctx, job.ID); delErr != nil {
				logutil.Error(ctx, "submit: cleanup delete failed after push error",
					"job_id", job.ID,
					"error", delErr,
				)
			}
			logutil.Error(ctx, "submit: queue push failed",
				"job_id", job.ID,
				"error", err,
			)
			http.Error(w, "internal server error", http.StatusInternalServerError)
			return
		}
		if !pushed {
			if delErr := s.Delete(ctx, job.ID); delErr != nil {
				logutil.Error(ctx, "submit: cleanup delete failed after full queue",
					"job_id", job.ID,
					"error", delErr,
				)
			}
			logutil.Warn(ctx, "submit: queue full, job rejected",
				"job_id", job.ID,
				"language", job.Language,
			)
			http.Error(w, "queue is full", http.StatusTooManyRequests)
			return
		}

		if err := stats.IncSubmitted(ctx); err != nil {
			logutil.Error(ctx, "submit: stats increment failed",
				"job_id", job.ID,
				"error", err,
			)
		}
		logutil.Info(ctx, "job submitted",
			"job_id", job.ID,
			"language", job.Language,
		)

		response := models.SubmitResponse{
			JobID:  jobID,
			Status: "pending",
		}

		writeJSON(ctx, w, response)
	}
}

func ResultHandler(s JobReader) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()

		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}

		id := strings.TrimPrefix(r.URL.Path, "/judex/result/")
		if id == "" || strings.Contains(id, "/") {
			http.Error(w, "invalid job id", http.StatusBadRequest)
			return
		}

		job, err := s.Get(ctx, id)
		if errors.Is(err, store.ErrNotFound) {
			logutil.Warn(ctx, "result: job not found",
				"job_id", id,
			)
			http.Error(w, "job not found", http.StatusNotFound)
			return
		}
		if err != nil {
			logutil.Error(ctx, "result: store get failed",
				"job_id", id,
				"error", err,
			)
			http.Error(w, "internal server error", http.StatusInternalServerError)
			return
		}

		logutil.Info(ctx, "result returned",
			"job_id", job.ID,
			"status", job.Status,
		)

		response := models.NewJobResponse(job)

		writeJSON(ctx, w, response)
	}
}

func HealthHandler(q QueueInspector, stats StatsCounter) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()

		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}

		submitted, completed, failed, err := stats.Snapshot(ctx)
		if err != nil {
			logutil.Error(ctx, "health: stats snapshot failed", "error", err)
			http.Error(w, "service unavailable", http.StatusServiceUnavailable)
			return
		}

		qLen, err := q.Len(ctx)
		if err != nil {
			logutil.Error(ctx, "health: queue length failed", "error", err)
			http.Error(w, "service unavailable", http.StatusServiceUnavailable)
			return
		}

		resp := models.HealthResponse{
			Status: "ok",

			QueueLength: int(qLen),
			QueueCap:    int(q.Cap()),

			Submitted: submitted,
			Completed: completed,
			Failed:    failed,
		}

		logutil.Info(ctx, "health check",
			"queue_length", resp.QueueLength,
			"queue_capacity", resp.QueueCap,
			"submitted", resp.Submitted,
			"completed", resp.Completed,
			"failed", resp.Failed,
		)

		writeJSON(ctx, w, resp)
	}
}
