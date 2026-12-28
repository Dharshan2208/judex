package executor

import (
	"context"
	"time"

	"github.com/Dharshan2208/judex/internal/metrics"
)

type PythonExecutor struct{}

func (p PythonExecutor) Execute(ctx context.Context, sb Runner) Result {
	start := time.Now()
	defer func() {
		metrics.ExecutionDuration.WithLabelValues("python").Observe(time.Since(start).Seconds())
	}()
	runStart := time.Now()
	res := sb.Execute(ctx, []string{"python3", "/workspace/main.py"})
	metrics.RunDuration.WithLabelValues("python").
		Observe(time.Since(runStart).Seconds())

	runRes, _ := classifyResult(res, "runtime_error", time.Since(start))
	return runRes
}
