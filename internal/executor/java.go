package executor

import (
	"context"
	"time"

	"github.com/Dharshan2208/judex/internal/metrics"
	"github.com/Dharshan2208/judex/internal/sandbox"
)

type JavaExecutor struct{}

func (j JavaExecutor) Execute(ctx context.Context, sb *sandbox.Sandbox) Result {
	start := time.Now()
	defer func() {
		metrics.ExecutionDuration.WithLabelValues("java").Observe(time.Since(start).Seconds())
	}()
	compileStart := time.Now()
	compileRes := sb.Execute(ctx,
		[]string{
			"javac",
			"/workspace/Main.java",
		},
	)
	metrics.CompileDuration.WithLabelValues("java").
		Observe(time.Since(compileStart).Seconds())

	if res, ok := classifyResult(compileRes, "compile_error", time.Since(start)); !ok {
		return res
	}

	runStart := time.Now()
	runRes := sb.Execute(ctx,
		[]string{
			"java",
			"-cp",
			"/workspace",
			"Main",
		},
	)
	metrics.RunDuration.WithLabelValues("java").
		Observe(time.Since(runStart).Seconds())

	res, _ := classifyResult(runRes, "runtime_error", time.Since(start))
	return res
}
