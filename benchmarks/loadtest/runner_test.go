package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Dharshan2208/judex/internal/models"
)

func newFakeJudexServer(t *testing.T, rejectAfter int32) *httptest.Server {
	t.Helper()

	var (
		mu        sync.Mutex
		jobs      = make(map[string]models.JobResponse)
		seq       atomic.Int32
		completed atomic.Uint64
	)

	mux := http.NewServeMux()
	mux.HandleFunc("/judex/run", func(w http.ResponseWriter, r *http.Request) {
		n := seq.Add(1)
		if rejectAfter > 0 && n > rejectAfter {
			http.Error(w, "Rate limit exceeded", http.StatusTooManyRequests)
			return
		}
		var req models.RunRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		id := "job-" + time.Now().Format("150405.000000") + "-" + string(rune('a'+(n%26))) + "-" + strings.ReplaceAll(req.Language, " ", "") + "-" + itoa(int(n))
		now := time.Now()
		mu.Lock()
		jobs[id] = models.JobResponse{
			ID:          id,
			Language:    req.Language,
			Status:      "completed",
			CreatedAt:   now.Add(-15 * time.Millisecond),
			ClaimedAt:   now.Add(-10 * time.Millisecond),
			CompletedAt: now,
			Result: models.RunResponse{
				Stdout:        "499500\n",
				Status:        "success",
				Language:      req.Language,
				ExecutionTime: 10,
			},
		}
		mu.Unlock()
		completed.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(models.SubmitResponse{JobID: id, Status: "pending"})
	})

	mux.HandleFunc("/judex/result/", func(w http.ResponseWriter, r *http.Request) {
		id := strings.TrimPrefix(r.URL.Path, "/judex/result/")
		mu.Lock()
		jr, ok := jobs[id]
		mu.Unlock()
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(jr)
	})

	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(models.HealthResponse{
			Status:    "ok",
			QueueCap:  1000000,
			Submitted: uint64(seq.Load()),
			Completed: completed.Load(),
		})
	})

	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}

func TestSummarizeDurations(t *testing.T) {
	stats := summarizeDurations([]time.Duration{
		10 * time.Millisecond,
		20 * time.Millisecond,
		30 * time.Millisecond,
		40 * time.Millisecond,
		50 * time.Millisecond,
	})
	if stats.Count != 5 || stats.MinMs != 10 || stats.P50Ms != 30 || stats.MaxMs != 50 {
		t.Fatalf("unexpected latency summary: %+v", stats)
	}
}

func TestRunnerModesAgainstMockServer(t *testing.T) {
	srv := newFakeJudexServer(t, 0)

	t.Run("e2e_mixed", func(t *testing.T) {
		runner, err := NewRunner(Config{
			Mode:         "e2e",
			BaseURL:      srv.URL,
			Language:     "mixed",
			Concurrency:  8,
			Requests:     25,
			PollInterval: 5 * time.Millisecond,
			DrainTimeout: 5 * time.Second,
			PayloadsDir:  "../payloads",
		})
		if err != nil {
			t.Fatalf("new runner: %v", err)
		}

		rep, err := runner.Run(context.Background())
		if err != nil {
			t.Fatalf("run e2e: %v", err)
		}
		if rep.Submit.Accepted != 25 || rep.Execution == nil || rep.Execution.Completed != 25 {
			t.Fatalf("expected 25 accepted and completed, got submit=%+v exec=%+v", rep.Submit, rep.Execution)
		}
		if len(rep.Execution.ByLanguage) != 5 {
			t.Fatalf("expected 5 language breakdowns, got %d", len(rep.Execution.ByLanguage))
		}
		if !strings.Contains(formatReport(rep), "By Language:") {
			t.Fatalf("expected formatted report to include language table")
		}
	})

	t.Run("load_rate", func(t *testing.T) {
		runner, err := NewRunner(Config{
			Mode:         "load",
			BaseURL:      srv.URL,
			Language:     "python",
			Concurrency:  4,
			Rate:         100,
			Duration:     150 * time.Millisecond,
			PollInterval: 5 * time.Millisecond,
			DrainTimeout: 5 * time.Second,
		})
		if err != nil {
			t.Fatalf("new runner: %v", err)
		}

		rep, err := runner.Run(context.Background())
		if err != nil {
			t.Fatalf("run load: %v", err)
		}
		if rep.Submit.Accepted == 0 || rep.Execution == nil || rep.Execution.Completed != rep.Submit.Accepted {
			t.Fatalf("unexpected load result: submit=%+v exec=%+v", rep.Submit, rep.Execution)
		}
	})

	t.Run("capacity_stops_on_errors", func(t *testing.T) {
		limitedSrv := newFakeJudexServer(t, 12)
		runner, err := NewRunner(Config{
			Mode:         "capacity",
			BaseURL:      limitedSrv.URL,
			Language:     "go",
			Requests:     10,
			Steps:        []int{2, 4, 8},
			PollInterval: 5 * time.Millisecond,
			DrainTimeout: 5 * time.Second,
			MaxErrorRate: 0.05,
		})
		if err != nil {
			t.Fatalf("new runner: %v", err)
		}

		rep, err := runner.Run(context.Background())
		if err != nil {
			t.Fatalf("run capacity: %v", err)
		}
		if len(rep.Steps) != 2 || !rep.Steps[0].Passed || rep.Steps[1].Passed {
			t.Fatalf("expected step 1 pass and step 2 fail on 429s, got %+v", rep.Steps)
		}
	})

	t.Run("random_ladder_no_poll", func(t *testing.T) {
		runner, err := NewRunner(Config{
			Mode:         "ladder",
			BaseURL:      srv.URL,
			Language:     "random",
			Concurrency:  10,
			RequestSteps: []int{25, 50, 100},
			NoPoll:       true,
			PayloadsDir:  "../payloads",
		})
		if err != nil {
			t.Fatalf("new runner: %v", err)
		}

		rep, err := runner.Run(context.Background())
		if err != nil {
			t.Fatalf("run ladder: %v", err)
		}
		if len(rep.Steps) != 3 {
			t.Fatalf("expected 3 ladder steps, got %d", len(rep.Steps))
		}
		if rep.Steps[2].Requests != 100 || rep.Steps[2].Submit.Accepted != 100 || len(rep.Steps[2].Submit.ByLanguage) == 0 {
			t.Fatalf("unexpected ladder final step: %+v", rep.Steps[2])
		}
	})
}
