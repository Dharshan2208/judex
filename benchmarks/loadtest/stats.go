package main

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/Dharshan2208/judex/internal/models"
)

type LatencyStats struct {
	Count  int     `json:"count"`
	MinMs  float64 `json:"min_ms"`
	MeanMs float64 `json:"mean_ms"`
	P50Ms  float64 `json:"p50_ms"`
	P90Ms  float64 `json:"p90_ms"`
	P95Ms  float64 `json:"p95_ms"`
	P99Ms  float64 `json:"p99_ms"`
	MaxMs  float64 `json:"max_ms"`
}

type SubmitSummary struct {
	Total       int            `json:"total"`
	Accepted    int            `json:"accepted"`
	RateLimited int            `json:"rate_limited"`
	QueueFull   int            `json:"queue_full"`
	ClientErr   int            `json:"client_errors"`
	ServerErr   int            `json:"server_errors"`
	NetErr      int            `json:"network_errors"`
	RPS         float64        `json:"rps"`
	DurationMs  float64        `json:"duration_ms"`
	Latency     LatencyStats   `json:"latency"`
	ByLanguage  map[string]int `json:"by_language,omitempty"`
}

type ExecutionSummary struct {
	Tracked         int                        `json:"tracked"`
	Completed       int                        `json:"completed"`
	CompileErrors   int                        `json:"compile_errors"`
	RuntimeErrors   int                        `json:"runtime_errors"`
	Timeouts        int                        `json:"timeouts"`
	InternalErrors  int                        `json:"internal_errors"`
	OtherErrors     int                        `json:"other_errors"`
	Unfinished      int                        `json:"unfinished"`
	PollErrors      int                        `json:"poll_errors"`
	DrainDurationMs float64                    `json:"drain_duration_ms"`
	DrainJobsPerSec float64                    `json:"drain_jobs_per_sec"`
	QueueWait       LatencyStats               `json:"queue_wait"`
	WorkerExec      LatencyStats               `json:"worker_exec"`
	SandboxReported LatencyStats               `json:"sandbox_reported"`
	EndToEnd        LatencyStats               `json:"end_to_end"`
	ByLanguage      map[string]LanguageSummary `json:"by_language,omitempty"`
}

type LanguageSummary struct {
	Submitted int          `json:"submitted"`
	Completed int          `json:"completed"`
	Failed    int          `json:"failed"`
	EndToEnd  LatencyStats `json:"end_to_end"`
}

type StepSummary struct {
	Concurrency int               `json:"concurrency"`
	Requests    int               `json:"requests"`
	ErrorRate   float64           `json:"error_rate"`
	Submit      SubmitSummary     `json:"submit"`
	Execution   *ExecutionSummary `json:"execution,omitempty"`
	Passed      bool              `json:"passed"`
}

type Report struct {
	Mode       string                 `json:"mode"`
	BaseURL    string                 `json:"base_url"`
	Language   string                 `json:"language"`
	StartedAt  time.Time              `json:"started_at"`
	FinishedAt time.Time              `json:"finished_at"`
	PreHealth  *models.HealthResponse `json:"pre_health,omitempty"`
	PostHealth *models.HealthResponse `json:"post_health,omitempty"`
	Submit     SubmitSummary          `json:"submit"`
	Execution  *ExecutionSummary      `json:"execution,omitempty"`
	Steps      []StepSummary          `json:"steps,omitempty"`
}

func summarizeDurations(samples []time.Duration) LatencyStats {
	if len(samples) == 0 {
		return LatencyStats{}
	}

	sorted := slices.Clone(samples)
	slices.Sort(sorted)

	var sum float64
	ms := make([]float64, len(sorted))
	for i, d := range sorted {
		v := float64(d) / float64(time.Millisecond)
		ms[i] = v
		sum += v
	}

	return LatencyStats{
		Count:  len(ms),
		MinMs:  ms[0],
		MeanMs: sum / float64(len(ms)),
		P50Ms:  percentile(ms, 0.50),
		P90Ms:  percentile(ms, 0.90),
		P95Ms:  percentile(ms, 0.95),
		P99Ms:  percentile(ms, 0.99),
		MaxMs:  ms[len(ms)-1],
	}
}

func percentile(sorted []float64, q float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	if len(sorted) == 1 {
		return sorted[0]
	}
	idx := q * float64(len(sorted)-1)
	lo := int(math.Floor(idx))
	hi := int(math.Ceil(idx))
	if lo == hi {
		return sorted[lo]
	}
	frac := idx - float64(lo)
	return sorted[lo]*(1-frac) + sorted[hi]*frac
}

func formatLatencyLine(label string, s LatencyStats) string {
	if s.Count == 0 {
		return fmt.Sprintf("  %-18s no samples", label)
	}
	return fmt.Sprintf(
		"  %-18s count=%d min=%.2fms mean=%.2fms p50=%.2fms p95=%.2fms p99=%.2fms max=%.2fms",
		label, s.Count, s.MinMs, s.MeanMs, s.P50Ms, s.P95Ms, s.P99Ms, s.MaxMs,
	)
}

func formatReport(r Report) string {
	var b strings.Builder
	fmt.Fprintf(&b, "=== Judex Load Test Report (%s) ===\n", r.Mode)
	fmt.Fprintf(&b, "Target: %s | Workload: %s | Duration: %s\n", r.BaseURL, r.Language, r.FinishedAt.Sub(r.StartedAt).Round(time.Millisecond))

	if r.PreHealth != nil {
		fmt.Fprintf(&b, "Health (before): queue=%d/%d submitted=%d completed=%d failed=%d\n",
			r.PreHealth.QueueLength, r.PreHealth.QueueCap, r.PreHealth.Submitted, r.PreHealth.Completed, r.PreHealth.Failed)
	}
	if r.PostHealth != nil {
		fmt.Fprintf(&b, "Health (after):  queue=%d/%d submitted=%d completed=%d failed=%d\n",
			r.PostHealth.QueueLength, r.PostHealth.QueueCap, r.PostHealth.Submitted, r.PostHealth.Completed, r.PostHealth.Failed)
	}

	if len(r.Steps) > 0 {
		b.WriteString("\nRamp Steps:\n")
		for _, step := range r.Steps {
			drainStr := "skipped"
			if step.Execution != nil {
				drainStr = fmt.Sprintf("%.2f jobs/s (completed=%d unfinished=%d)",
					step.Execution.DrainJobsPerSec, step.Execution.Completed, step.Execution.Unfinished)
			}
			fmt.Fprintf(&b, "  req=%-7d c=%-4d submit_rps=%.2f p50=%.2fms p95=%.2fms p99=%.2fms err=%.2f%% 429=%d 5xx=%d net=%d drain=%s pass=%v\n",
				step.Requests, step.Concurrency, step.Submit.RPS,
				step.Submit.Latency.P50Ms, step.Submit.Latency.P95Ms, step.Submit.Latency.P99Ms,
				step.ErrorRate*100, step.Submit.RateLimited+step.Submit.QueueFull,
				step.Submit.ServerErr, step.Submit.NetErr, drainStr, step.Passed)
		}
		return b.String()
	}

	fmt.Fprintf(&b, "\nSubmission:\n")
	fmt.Fprintf(&b, "  total=%d accepted=%d rate_limited=%d queue_full=%d 4xx=%d 5xx=%d net_err=%d\n",
		r.Submit.Total, r.Submit.Accepted, r.Submit.RateLimited, r.Submit.QueueFull, r.Submit.ClientErr, r.Submit.ServerErr, r.Submit.NetErr)
	fmt.Fprintf(&b, "  throughput=%.2f req/s (%.2fms)\n", r.Submit.RPS, r.Submit.DurationMs)
	b.WriteString(formatLatencyLine("submit_latency", r.Submit.Latency) + "\n")
	if len(r.Submit.ByLanguage) > 1 {
		langs := make([]string, 0, len(r.Submit.ByLanguage))
		for lang := range r.Submit.ByLanguage {
			langs = append(langs, lang)
		}
		slices.Sort(langs)
		parts := make([]string, 0, len(langs))
		for _, lang := range langs {
			parts = append(parts, fmt.Sprintf("%s=%d", lang, r.Submit.ByLanguage[lang]))
		}
		fmt.Fprintf(&b, "  submitted_by_lang  %s\n", strings.Join(parts, " "))
	}

	if r.Execution != nil {
		fmt.Fprintf(&b, "\nEnd-to-End Execution:\n")
		fmt.Fprintf(&b, "  tracked=%d completed=%d compile_err=%d runtime_err=%d timeout=%d internal_err=%d unfinished=%d poll_err=%d\n",
			r.Execution.Tracked, r.Execution.Completed, r.Execution.CompileErrors,
			r.Execution.RuntimeErrors, r.Execution.Timeouts, r.Execution.InternalErrors,
			r.Execution.Unfinished, r.Execution.PollErrors)
		fmt.Fprintf(&b, "  drain_throughput=%.2f jobs/s (%.2fms)\n", r.Execution.DrainJobsPerSec, r.Execution.DrainDurationMs)
		b.WriteString(formatLatencyLine("queue_wait", r.Execution.QueueWait) + "\n")
		b.WriteString(formatLatencyLine("worker_exec", r.Execution.WorkerExec) + "\n")
		b.WriteString(formatLatencyLine("sandbox_exec", r.Execution.SandboxReported) + "\n")
		b.WriteString(formatLatencyLine("end_to_end", r.Execution.EndToEnd) + "\n")

		if len(r.Execution.ByLanguage) > 1 {
			langs := make([]string, 0, len(r.Execution.ByLanguage))
			for lang := range r.Execution.ByLanguage {
				langs = append(langs, lang)
			}
			slices.Sort(langs)
			b.WriteString("\nBy Language:\n")
			for _, lang := range langs {
				ls := r.Execution.ByLanguage[lang]
				fmt.Fprintf(&b, "  %-8s submitted=%d completed=%d failed=%d e2e_p50=%.2fms e2e_p95=%.2fms e2e_p99=%.2fms\n",
					lang, ls.Submitted, ls.Completed, ls.Failed, ls.EndToEnd.P50Ms, ls.EndToEnd.P95Ms, ls.EndToEnd.P99Ms)
			}
		}
	}

	return b.String()
}
