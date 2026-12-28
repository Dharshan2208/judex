package executor

import (
	"context"
	"time"

	"github.com/Dharshan2208/judex/internal/metrics"
	"github.com/Dharshan2208/judex/internal/sandbox"
)

type CppExecutor struct{}

func (c CppExecutor) Execute(ctx context.Context, sb *sandbox.Sandbox) Result {
	start := time.Now()
	defer func() {
		metrics.ExecutionDuration.WithLabelValues("cpp").Observe(time.Since(start).Seconds())
	}()
	compileStart := time.Now()
	compileResult := sb.Execute(ctx,
		[]string{
			"g++",
			"/workspace/main.cpp",
			"-o",
			"app",
		},
	)
	metrics.CompileDuration.WithLabelValues("cpp").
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
	metrics.RunDuration.WithLabelValues("cpp").
		Observe(time.Since(runStart).Seconds())

	res, _ := classifyResult(runResult, "runtime_error", time.Since(start))
	return res
}
