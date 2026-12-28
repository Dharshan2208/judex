package executor

import (
	"context"
	"time"

	"github.com/Dharshan2208/judex/internal/metrics"
	"github.com/Dharshan2208/judex/internal/sandbox"
)

type GoExecutor struct{}

func (g GoExecutor) Execute(ctx context.Context, sb *sandbox.Sandbox) Result {
	start := time.Now()
	defer func() {
		metrics.ExecutionDuration.WithLabelValues("go").Observe(time.Since(start).Seconds())
	}()
	compileStart := time.Now()
	compileRes := sb.Execute(ctx,
		[]string{
			"go",
			"build",
			"-o",
			"/workspace/app",
			"/workspace/main.go",
		},
	)
	metrics.CompileDuration.WithLabelValues("go").
		Observe(time.Since(compileStart).Seconds())

	if res, ok := classifyResult(compileRes, "compile_error", time.Since(start)); !ok {
		return res
	}

	runStart := time.Now()
	runRes := sb.Execute(ctx,
		[]string{
			"./app",
		},
	)
	metrics.RunDuration.WithLabelValues("go").
		Observe(time.Since(runStart).Seconds())

	res, _ := classifyResult(runRes, "runtime_error", time.Since(start))
	return res
}
