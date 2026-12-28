package executor

import (
	"context"
	"time"

	"github.com/Dharshan2208/judex/internal/metrics"
	"github.com/Dharshan2208/judex/internal/sandbox"
)

type CExecutor struct{}

func (c CExecutor) Execute(ctx context.Context, sb *sandbox.Sandbox) Result {
	start := time.Now()
	defer func() {
		metrics.ExecutionDuration.WithLabelValues("c").Observe(time.Since(start).Seconds())
	}()
	compileStart := time.Now()
	compileResult := sb.Execute(ctx,
		[]string{
			"gcc",
			"/workspace/main.c",
			"-o",
			"/workspace/app",
		},
	)
	metrics.CompileDuration.WithLabelValues("c").
		Observe(time.Since(compileStart).Seconds())

	if res, ok := classifyResult(compileResult, "compile_error", time.Since(start)); !ok {
		return res
	}

	runStart := time.Now()
	runResult := sb.Execute(ctx,
		[]string{
			"/workspace/app",
		},
	)
	metrics.RunDuration.WithLabelValues("c").
		Observe(time.Since(runStart).Seconds())

	res, _ := classifyResult(runResult, "runtime_error", time.Since(start))
	return res
}
