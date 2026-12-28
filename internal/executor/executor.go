package executor

import (
	"context"
	"errors"
	"time"

	"github.com/Dharshan2208/judex/internal/sandbox"
)

type Result struct {
	Stdout        string
	Stderr        string
	Status        string
	ExecutionTime int64
}

type Runner interface {
	Execute(ctx context.Context, command []string) sandbox.Result
}

type Executor interface {
	Execute(ctx context.Context, sb Runner) Result
}

func classifyResult(res sandbox.Result, failureStatus string, elapsed time.Duration) (Result, bool) {
	if errors.Is(res.Error, context.DeadlineExceeded) {
		stderr := res.Stderr
		if stderr == "" {
			stderr = "execution timeout"
		}
		return Result{
			Stdout:        res.Stdout,
			Stderr:        stderr,
			Status:        "timeout",
			ExecutionTime: elapsed.Milliseconds(),
		}, false
	}

	if res.Error != nil {
		stderr := res.Stderr
		if stderr == "" {
			stderr = res.Error.Error()
		}
		return Result{
			Stdout:        res.Stdout,
			Stderr:        stderr,
			Status:        "internal_error",
			ExecutionTime: elapsed.Milliseconds(),
		}, false
	}

	if res.Status != "success" {
		return Result{
			Stdout:        res.Stdout,
			Stderr:        res.Stderr,
			Status:        failureStatus,
			ExecutionTime: elapsed.Milliseconds(),
		}, false
	}

	return Result{
		Stdout:        res.Stdout,
		Stderr:        res.Stderr,
		Status:        "success",
		ExecutionTime: elapsed.Milliseconds(),
	}, true
}
