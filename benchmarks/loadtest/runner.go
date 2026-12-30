package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Dharshan2208/judex/internal/models"
)

type Config struct {
	Mode           string
	BaseURL        string
	Language       string
	RandomLanguage bool
	Concurrency    int
	Requests       int
	RequestSteps   []int
	Rate           float64
	Duration       time.Duration
	Steps          []int
	PollInterval   time.Duration
	DrainTimeout   time.Duration
	HTTPTimeout    time.Duration
	NoPoll         bool
	PayloadsDir    string
	MaxErrorRate   float64
}

type workloadItem struct {
	Language string
	Payload  []byte
}

type submittedJob struct {
	ID       string
	Language string
}

type submitOutcome struct {
	statusCode int
	body       string
	latency    time.Duration
	err        error
	job        submittedJob
}

var defaultPayloads = map[string]models.RunRequest{
	"python": {Language: "python", Code: "print(sum(range(1000)))"},
	"c":      {Language: "c", Code: "#include <stdio.h>\nint main(void){long s=0;for(int i=0;i<1000;i++)s+=i;printf(\"%ld\\n\",s);return 0;}"},
	"cpp":    {Language: "cpp", Code: "#include <iostream>\nint main(){long s=0;for(int i=0;i<1000;i++)s+=i;std::cout<<s<<\"\\n\";return 0;}"},
	"go":     {Language: "go", Code: "package main\nimport \"fmt\"\nfunc main(){s:=0;for i:=0;i<1000;i++{s+=i};fmt.Println(s)}"},
	"java":   {Language: "java", Code: "public class Main { public static void main(String[] args) { long s = 0; for (int i = 0; i < 1000; i++) s += i; System.out.println(s); } }"},
}

type Runner struct {
	cfg       Config
	client    *http.Client
	workloads []workloadItem
}

func NewRunner(cfg Config) (*Runner, error) {
	cfg.BaseURL = strings.TrimRight(cfg.BaseURL, "/")
	if cfg.Concurrency <= 0 {
		cfg.Concurrency = 1
	}
	if cfg.PollInterval <= 0 {
		cfg.PollInterval = 150 * time.Millisecond
	}
	if cfg.DrainTimeout <= 0 {
		cfg.DrainTimeout = 5 * time.Minute
	}
	if cfg.HTTPTimeout <= 0 {
		cfg.HTTPTimeout = 30 * time.Second
	}

	if cfg.Language == "random" || cfg.Language == "mixed-random" {
		cfg.RandomLanguage = true
	}

	workloads, err := loadWorkloads(cfg.Language, cfg.PayloadsDir)
	if err != nil {
		return nil, err
	}

	maxConns := max(256, cfg.Concurrency*2)
	transport := &http.Transport{
		MaxIdleConns:        maxConns,
		MaxIdleConnsPerHost: maxConns,
		MaxConnsPerHost:     0,
		IdleConnTimeout:     90 * time.Second,
	}

	return &Runner{
		cfg:       cfg,
		workloads: workloads,
		client: &http.Client{
			Timeout:   cfg.HTTPTimeout,
			Transport: transport,
		},
	}, nil
}

func loadWorkloads(lang, payloadsDir string) ([]workloadItem, error) {
	order := []string{"python", "c", "cpp", "go", "java"}
	var targets []string
	if lang == "" || lang == "mixed" || lang == "random" || lang == "mixed-random" {
		targets = order
	} else {
		if _, ok := defaultPayloads[lang]; !ok {
			return nil, fmt.Errorf("unsupported language %q (choose python|c|cpp|go|java|mixed|random)", lang)
		}
		targets = []string{lang}
	}

	items := make([]workloadItem, 0, len(targets))
	for _, target := range targets {
		var raw []byte
		if payloadsDir != "" {
			path := filepath.Join(payloadsDir, target+".json")
			if data, err := os.ReadFile(path); err == nil {
				raw = bytes.TrimSpace(data)
			}
		}
		if len(raw) == 0 {
			encoded, err := json.Marshal(defaultPayloads[target])
			if err != nil {
				return nil, err
			}
			raw = encoded
		}
		items = append(items, workloadItem{Language: target, Payload: raw})
	}
	return items, nil
}

func (r *Runner) Run(ctx context.Context) (Report, error) {
	report := Report{
		Mode:      r.cfg.Mode,
		BaseURL:   r.cfg.BaseURL,
		Language:  r.cfg.Language,
		StartedAt: time.Now(),
	}

	if h, err := r.fetchHealth(ctx); err == nil {
		report.PreHealth = h
	}

	switch r.cfg.Mode {
	case "e2e", "burst":
		submit, jobs := r.runBurst(ctx, r.cfg.Concurrency, r.cfg.Requests)
		report.Submit = submit
		if !r.cfg.NoPoll && len(jobs) > 0 {
			report.Execution = r.drainJobs(ctx, jobs, report.StartedAt)
		}
	case "load":
		report.Submit, report.Execution = r.runConcurrentMode(ctx, report.StartedAt, func(jobCh chan<- submittedJob) SubmitSummary {
			return r.runRateLoad(ctx, r.cfg.Concurrency, r.cfg.Rate, r.cfg.Duration, jobCh)
		})
	case "soak":
		report.Submit, report.Execution = r.runConcurrentMode(ctx, report.StartedAt, func(jobCh chan<- submittedJob) SubmitSummary {
			return r.runDurationBurst(ctx, r.cfg.Concurrency, r.cfg.Duration, jobCh)
		})
	case "capacity":
		report.Steps = r.runCapacityRamp(ctx)
		if len(report.Steps) > 0 {
			report.Submit = report.Steps[len(report.Steps)-1].Submit
			report.Execution = report.Steps[len(report.Steps)-1].Execution
		}
	case "ladder":
		report.Steps = r.runRequestLadder(ctx)
		if len(report.Steps) > 0 {
			report.Submit = report.Steps[len(report.Steps)-1].Submit
			report.Execution = report.Steps[len(report.Steps)-1].Execution
		}
	default:
		return Report{}, fmt.Errorf("unknown mode %q (choose e2e|load|soak|capacity|ladder)", r.cfg.Mode)
	}

	if h, err := r.fetchHealth(ctx); err == nil {
		report.PostHealth = h
	}
	report.FinishedAt = time.Now()
	return report, nil
}

func (r *Runner) pickWorkload(idx int) workloadItem {
	if r.cfg.RandomLanguage && len(r.workloads) > 1 {
		return r.workloads[rand.IntN(len(r.workloads))]
	}
	return r.workloads[idx%len(r.workloads)]
}

func (r *Runner) runBurst(ctx context.Context, concurrency, totalRequests int) (SubmitSummary, []submittedJob) {
	if totalRequests <= 0 {
		return SubmitSummary{}, nil
	}
	var seq atomic.Int64
	outcomes := make([]submitOutcome, totalRequests)

	start := time.Now()
	var wg sync.WaitGroup
	workers := min(concurrency, totalRequests)
	wg.Add(workers)
	for range workers {
		go func() {
			defer wg.Done()
			for {
				idx := int(seq.Add(1) - 1)
				if idx >= totalRequests {
					return
				}
				wl := r.pickWorkload(idx)
				outcomes[idx] = r.submitOnce(ctx, wl)
			}
		}()
	}
	wg.Wait()
	return summarizeOutcomes(outcomes, time.Since(start), !r.cfg.NoPoll)
}

func (r *Runner) runConcurrentMode(
	ctx context.Context,
	startedAt time.Time,
	submitFn func(jobCh chan<- submittedJob) SubmitSummary,
) (SubmitSummary, *ExecutionSummary) {
	if r.cfg.NoPoll {
		return submitFn(nil), nil
	}

	jobCh := make(chan submittedJob, max(64, r.cfg.Concurrency*4))
	var execSummary *ExecutionSummary
	var pollWG sync.WaitGroup
	pollWG.Add(1)
	go func() {
		defer pollWG.Done()
		execSummary = r.drainJobStream(ctx, jobCh, startedAt)
	}()

	submit := submitFn(jobCh)
	close(jobCh)
	pollWG.Wait()
	if execSummary != nil && execSummary.Tracked == 0 {
		return submit, nil
	}
	return submit, execSummary
}

func (r *Runner) runDurationBurst(ctx context.Context, concurrency int, dur time.Duration, jobCh chan<- submittedJob) SubmitSummary {
	runCtx, cancel := context.WithTimeout(ctx, dur)
	defer cancel()

	var (
		mu       sync.Mutex
		outcomes []submitOutcome
		seq      atomic.Int64
		wg       sync.WaitGroup
	)
	start := time.Now()
	wg.Add(concurrency)
	for range concurrency {
		go func() {
			defer wg.Done()
			for runCtx.Err() == nil {
				idx := int(seq.Add(1) - 1)
				wl := r.pickWorkload(idx)
				out := r.submitOnce(runCtx, wl)
				if runCtx.Err() != nil && out.err != nil {
					return
				}
				if jobCh != nil && out.err == nil && out.statusCode == http.StatusOK && out.job.ID != "" {
					select {
					case jobCh <- out.job:
					case <-ctx.Done():
					}
				}
				mu.Lock()
				outcomes = append(outcomes, out)
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	summary, _ := summarizeOutcomes(outcomes, time.Since(start), false)
	return summary
}

func (r *Runner) runRateLoad(ctx context.Context, concurrency int, rps float64, dur time.Duration, jobCh chan<- submittedJob) SubmitSummary {
	if rps <= 0 {
		return r.runDurationBurst(ctx, concurrency, dur, jobCh)
	}
	runCtx, cancel := context.WithTimeout(ctx, dur)
	defer cancel()

	interval := time.Duration(float64(time.Second) / rps)
	if interval < time.Microsecond {
		interval = time.Microsecond
	}

	ticks := make(chan int, concurrency*4)
	go func() {
		defer close(ticks)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		idx := 0
		for {
			select {
			case <-runCtx.Done():
				return
			case <-ticker.C:
				select {
				case ticks <- idx:
					idx++
				case <-runCtx.Done():
					return
				}
			}
		}
	}()

	var (
		mu       sync.Mutex
		outcomes []submitOutcome
		wg       sync.WaitGroup
	)
	start := time.Now()
	wg.Add(concurrency)
	for range concurrency {
		go func() {
			defer wg.Done()
			for idx := range ticks {
				wl := r.pickWorkload(idx)
				out := r.submitOnce(ctx, wl)
				if jobCh != nil && out.err == nil && out.statusCode == http.StatusOK && out.job.ID != "" {
					select {
					case jobCh <- out.job:
					case <-ctx.Done():
					}
				}
				mu.Lock()
				outcomes = append(outcomes, out)
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	summary, _ := summarizeOutcomes(outcomes, time.Since(start), false)
	return summary
}

func (r *Runner) runCapacityRamp(ctx context.Context) []StepSummary {
	steps := r.cfg.Steps
	if len(steps) == 0 {
		steps = []int{10, 25, 50, 100, 200}
	}

	results := make([]StepSummary, 0, len(steps))
	for _, c := range steps {
		reqs := max(c*4, r.cfg.Requests)
		step, passed := r.runStep(ctx, c, reqs)
		results = append(results, step)
		if !passed {
			break
		}
	}
	return results
}

func (r *Runner) runRequestLadder(ctx context.Context) []StepSummary {
	reqSteps := r.cfg.RequestSteps
	if len(reqSteps) == 0 {
		reqSteps = []int{1000, 5000, 10000, 25000, 50000, 100000}
	}

	results := make([]StepSummary, 0, len(reqSteps))
	for _, reqs := range reqSteps {
		step, passed := r.runStep(ctx, r.cfg.Concurrency, reqs)
		results = append(results, step)
		if !passed {
			break
		}
	}
	return results
}

func (r *Runner) runStep(ctx context.Context, c, reqs int) (StepSummary, bool) {
	stepStart := time.Now()
	submit, jobs := r.runBurst(ctx, c, reqs)

	var execSummary *ExecutionSummary
	if !r.cfg.NoPoll && len(jobs) > 0 {
		execSummary = r.drainJobs(ctx, jobs, stepStart)
	}

	failures := submit.RateLimited + submit.QueueFull + submit.ClientErr + submit.ServerErr + submit.NetErr
	if execSummary != nil {
		failures += execSummary.InternalErrors + execSummary.Timeouts + execSummary.Unfinished
	}
	errRate := 0.0
	if submit.Total > 0 {
		errRate = float64(failures) / float64(submit.Total)
	}
	passed := errRate <= r.cfg.MaxErrorRate

	return StepSummary{
		Concurrency: c,
		Requests:    reqs,
		ErrorRate:   errRate,
		Submit:      submit,
		Execution:   execSummary,
		Passed:      passed,
	}, passed
}
