package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

func parseSteps(raw string) ([]int, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	parts := strings.Split(raw, ",")
	steps := make([]int, 0, len(parts))
	for _, p := range parts {
		v, err := strconv.Atoi(strings.TrimSpace(p))
		if err != nil || v <= 0 {
			return nil, fmt.Errorf("invalid step concurrency %q", p)
		}
		steps = append(steps, v)
	}
	return steps, nil
}

func main() {
	var (
		mode            = flag.String("mode", "e2e", "benchmark mode: e2e|load|soak|capacity|ladder")
		baseURL         = flag.String("url", "http://localhost:8080", "base API URL")
		language        = flag.String("lang", "python", "language payload: python|c|cpp|go|java|mixed|random")
		randomLang      = flag.Bool("random", false, "pick random language from mixed set per request")
		concurrency     = flag.Int("concurrency", 50, "concurrent client workers")
		requests        = flag.Int("requests", 200, "total requests for e2e mode")
		requestStepsRaw = flag.String("requests-steps", "1000,5000,10000,25000,50000,100000", "comma-separated request counts for ladder mode")
		rate            = flag.Float64("rate", 50, "target request/sec for load mode")
		duration        = flag.Duration("duration", 15*time.Second, "duration for load/soak modes")
		stepsRaw        = flag.String("steps", "100,1000", "comma-separated concurrency steps for capacity mode")
		pollInterval    = flag.Duration("poll-interval", 150*time.Millisecond, "polling interval for job results")
		drainTimeout    = flag.Duration("drain-timeout", 5*time.Minute, "max time to wait for queued jobs to finish")
		httpTimeout     = flag.Duration("http-timeout", 30*time.Second, "per-request HTTP timeout")
		noPoll          = flag.Bool("no-poll", false, "skip polling /judex/result/{id}")
		payloadsDir     = flag.String("payloads-dir", filepath.Join("benchmarks", "payloads"), "directory containing language JSON payloads")
		maxErrRate      = flag.Float64("max-error-rate", 0.01, "max tolerated error rate in capacity/ladder modes")
		outFile         = flag.String("out", "", "optional path to write JSON report")
	)
	flag.Parse()

	steps, err := parseSteps(*stepsRaw)
	if err != nil {
		fmt.Fprintf(os.Stderr, "invalid --steps: %v\n", err)
		os.Exit(1)
	}
	requestSteps, err := parseSteps(*requestStepsRaw)
	if err != nil {
		fmt.Fprintf(os.Stderr, "invalid --requests-steps: %v\n", err)
		os.Exit(1)
	}

	runner, err := NewRunner(Config{
		Mode:           *mode,
		BaseURL:        *baseURL,
		Language:       *language,
		RandomLanguage: *randomLang,
		Concurrency:    *concurrency,
		Requests:       *requests,
		RequestSteps:   requestSteps,
		Rate:           *rate,
		Duration:       *duration,
		Steps:          steps,
		PollInterval:   *pollInterval,
		DrainTimeout:   *drainTimeout,
		HTTPTimeout:    *httpTimeout,
		NoPoll:         *noPoll,
		PayloadsDir:    *payloadsDir,
		MaxErrorRate:   *maxErrRate,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "init runner: %v\n", err)
		os.Exit(1)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	report, err := runner.Run(ctx)
	if err != nil {
		fmt.Fprintf(os.Stderr, "run failed: %v\n", err)
		os.Exit(1)
	}

	fmt.Print(formatReport(report))

	if *outFile != "" {
		if dir := filepath.Dir(*outFile); dir != "." && dir != "" {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				fmt.Fprintf(os.Stderr, "create output directory: %v\n", err)
				os.Exit(1)
			}
		}
		data, err := json.MarshalIndent(report, "", "  ")
		if err != nil {
			fmt.Fprintf(os.Stderr, "marshal report: %v\n", err)
			os.Exit(1)
		}
		if err := os.WriteFile(*outFile, data, 0o644); err != nil {
			fmt.Fprintf(os.Stderr, "write report: %v\n", err)
			os.Exit(1)
		}
		fmt.Printf("\nSaved JSON report to %s\n", *outFile)
	}
}
