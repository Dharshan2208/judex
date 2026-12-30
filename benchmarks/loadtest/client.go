package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/Dharshan2208/judex/internal/models"
)

func (r *Runner) submitOnce(ctx context.Context, wl workloadItem) submitOutcome {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, r.cfg.BaseURL+"/judex/run", bytes.NewReader(wl.Payload))
	if err != nil {
		return submitOutcome{err: err}
	}
	req.Header.Set("Content-Type", "application/json")

	start := time.Now()
	resp, err := r.client.Do(req)
	elapsed := time.Since(start)
	if err != nil {
		return submitOutcome{latency: elapsed, err: err}
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode == http.StatusOK && r.cfg.NoPoll {
		if _, copyErr := io.Copy(io.Discard, resp.Body); copyErr != nil {
			return submitOutcome{statusCode: resp.StatusCode, latency: elapsed, err: copyErr}
		}
		return submitOutcome{
			statusCode: resp.StatusCode,
			latency:    elapsed,
			job:        submittedJob{Language: wl.Language},
		}
	}

	raw, readErr := io.ReadAll(resp.Body)
	if readErr != nil {
		return submitOutcome{statusCode: resp.StatusCode, latency: elapsed, err: readErr}
	}

	out := submitOutcome{
		statusCode: resp.StatusCode,
		latency:    elapsed,
		job:        submittedJob{Language: wl.Language},
	}
	if resp.StatusCode == http.StatusOK {
		var sr models.SubmitResponse
		if err := json.Unmarshal(raw, &sr); err != nil {
			out.err = err
			return out
		}
		out.job.ID = sr.JobID
	} else {
		out.body = string(raw)
	}
	return out
}

func summarizeOutcomes(outcomes []submitOutcome, elapsed time.Duration, collectJobs bool) (SubmitSummary, []submittedJob) {
	summary := SubmitSummary{
		Total:      len(outcomes),
		DurationMs: float64(elapsed) / float64(time.Millisecond),
		ByLanguage: make(map[string]int),
	}
	if elapsed > 0 {
		summary.RPS = float64(len(outcomes)) / elapsed.Seconds()
	}

	latencies := make([]time.Duration, 0, len(outcomes))
	var jobs []submittedJob
	if collectJobs {
		jobs = make([]submittedJob, 0, len(outcomes))
	}
	for _, out := range outcomes {
		latencies = append(latencies, out.latency)
		if out.err != nil {
			summary.NetErr++
			continue
		}
		switch out.statusCode {
		case http.StatusOK:
			summary.Accepted++
			if out.job.Language != "" {
				summary.ByLanguage[out.job.Language]++
			}
			if collectJobs && out.job.ID != "" {
				jobs = append(jobs, out.job)
			}
		case http.StatusTooManyRequests:
			if strings.Contains(strings.ToLower(out.body), "queue") {
				summary.QueueFull++
			} else {
				summary.RateLimited++
			}
		default:
			if out.statusCode >= 500 {
				summary.ServerErr++
			} else {
				summary.ClientErr++
			}
		}
	}
	summary.Latency = summarizeDurations(latencies)
	return summary, jobs
}

func (r *Runner) drainJobs(ctx context.Context, jobs []submittedJob, startedAt time.Time) *ExecutionSummary {
	pending := make(chan submittedJob, len(jobs))
	for _, j := range jobs {
		pending <- j
	}
	close(pending)
	return r.drainJobStream(ctx, pending, startedAt)
}

func (r *Runner) drainJobStream(ctx context.Context, pending <-chan submittedJob, startedAt time.Time) *ExecutionSummary {
	drainCtx, cancel := context.WithTimeout(ctx, r.cfg.DrainTimeout)
	defer cancel()

	var (
		mu              sync.Mutex
		queueWaits      []time.Duration
		workerExecs     []time.Duration
		sandboxReported []time.Duration
		e2es            []time.Duration
		langE2Es        = make(map[string][]time.Duration)
		summary         = &ExecutionSummary{
			ByLanguage: make(map[string]LanguageSummary),
		}
		wg sync.WaitGroup
	)

	pollers := max(4, r.cfg.Concurrency)
	wg.Add(pollers)
	for range pollers {
		go func() {
			defer wg.Done()
			for j := range pending {
				mu.Lock()
				summary.Tracked++
				ls := summary.ByLanguage[j.Language]
				ls.Submitted++
				summary.ByLanguage[j.Language] = ls
				mu.Unlock()

				jr, pollErrs, done := r.pollUntilTerminal(drainCtx, j.ID)
				mu.Lock()
				summary.PollErrors += pollErrs
				if !done {
					summary.Unfinished++
					ls = summary.ByLanguage[j.Language]
					ls.Failed++
					summary.ByLanguage[j.Language] = ls
					mu.Unlock()
					continue
				}

				ls = summary.ByLanguage[j.Language]
				switch jr.Status {
				case "completed":
					summary.Completed++
					ls.Completed++
				case "compile_error":
					summary.CompileErrors++
					ls.Failed++
				case "runtime_error":
					summary.RuntimeErrors++
					ls.Failed++
				case "timeout":
					summary.Timeouts++
					ls.Failed++
				case "internal_error":
					summary.InternalErrors++
					ls.Failed++
				default:
					summary.OtherErrors++
					ls.Failed++
				}
				summary.ByLanguage[j.Language] = ls

				if !jr.CreatedAt.IsZero() && !jr.ClaimedAt.IsZero() && !jr.ClaimedAt.Before(jr.CreatedAt) {
					queueWaits = append(queueWaits, jr.ClaimedAt.Sub(jr.CreatedAt))
				}
				if !jr.ClaimedAt.IsZero() && !jr.CompletedAt.IsZero() && !jr.CompletedAt.Before(jr.ClaimedAt) {
					workerExecs = append(workerExecs, jr.CompletedAt.Sub(jr.ClaimedAt))
				}
				if jr.Result.ExecutionTime > 0 {
					sandboxReported = append(sandboxReported, time.Duration(jr.Result.ExecutionTime)*time.Millisecond)
				}
				if !jr.CreatedAt.IsZero() && !jr.CompletedAt.IsZero() && !jr.CompletedAt.Before(jr.CreatedAt) {
					d := jr.CompletedAt.Sub(jr.CreatedAt)
					e2es = append(e2es, d)
					langE2Es[j.Language] = append(langE2Es[j.Language], d)
				}
				mu.Unlock()
			}
		}()
	}
	wg.Wait()

	drainElapsed := time.Since(startedAt)
	summary.DrainDurationMs = float64(drainElapsed) / float64(time.Millisecond)
	if drainElapsed > 0 {
		summary.DrainJobsPerSec = float64(summary.Completed) / drainElapsed.Seconds()
	}
	summary.QueueWait = summarizeDurations(queueWaits)
	summary.WorkerExec = summarizeDurations(workerExecs)
	summary.SandboxReported = summarizeDurations(sandboxReported)
	summary.EndToEnd = summarizeDurations(e2es)
	for lang, ls := range summary.ByLanguage {
		ls.EndToEnd = summarizeDurations(langE2Es[lang])
		summary.ByLanguage[lang] = ls
	}
	return summary
}

func (r *Runner) pollUntilTerminal(ctx context.Context, jobID string) (models.JobResponse, int, bool) {
	pollErrs := 0
	for {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, r.cfg.BaseURL+"/judex/result/"+jobID, nil)
		if err != nil {
			return models.JobResponse{}, pollErrs + 1, false
		}
		resp, err := r.client.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return models.JobResponse{}, pollErrs, false
			}
			pollErrs++
		} else {
			raw, readErr := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if readErr != nil || resp.StatusCode != http.StatusOK {
				pollErrs++
			} else {
				var jr models.JobResponse
				if jsonErr := json.Unmarshal(raw, &jr); jsonErr != nil {
					pollErrs++
				} else if jr.Status != "pending" && jr.Status != "running" {
					return jr, pollErrs, true
				}
			}
		}

		timer := time.NewTimer(r.cfg.PollInterval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return models.JobResponse{}, pollErrs, false
		case <-timer.C:
		}
	}
}

func (r *Runner) fetchHealth(ctx context.Context) (*models.HealthResponse, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, r.cfg.BaseURL+"/health", nil)
	if err != nil {
		return nil, err
	}
	resp, err := r.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("health returned %d", resp.StatusCode)
	}
	var h models.HealthResponse
	if err := json.NewDecoder(resp.Body).Decode(&h); err != nil {
		return nil, err
	}
	return &h, nil
}
