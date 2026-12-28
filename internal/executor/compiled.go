package executor

import (
	"context"
	"time"

	"github.com/Dharshan2208/judex/internal/metrics"
)

type CExecutor struct{}

func (CExecutor) Execute(ctx context.Context, sb Runner) Result {
	return executeCompiled(
		ctx,
		sb,
		"c",
		[]string{"gcc", "/workspace/main.c", "-o", "/workspace/app"},
		[]string{"/workspace/app"},
	)
}

type CppExecutor struct{}

func (CppExecutor) Execute(ctx context.Context, sb Runner) Result {
	return executeCompiled(
		ctx,
		sb,
		"cpp",
		[]string{"g++", "/workspace/main.cpp", "-o", "/workspace/app"},
		[]string{"/workspace/app"},
	)
}

type GoExecutor struct{}

func (GoExecutor) Execute(ctx context.Context, sb Runner) Result {
	return executeCompiled(
		ctx,
		sb,
		"go",
		[]string{"go", "build", "-o", "/workspace/app", "/workspace/main.go"},
		[]string{"/workspace/app"},
	)
}

type JavaExecutor struct{}

func (JavaExecutor) Execute(ctx context.Context, sb Runner) Result {
	return executeCompiled(
		ctx,
		sb,
		"java",
		[]string{"javac", "/workspace/Main.java"},
		[]string{"java", "-cp", "/workspace", "Main"},
	)
}

func executeCompiled(ctx context.Context, sb Runner, lang string, compileCmd, runCmd []string) Result {
	start := time.Now()
	defer func() {
		metrics.ExecutionDuration.WithLabelValues(lang).Observe(time.Since(start).Seconds())
	}()

	compileStart := time.Now()
	compileRes := sb.Execute(ctx, compileCmd)
	metrics.CompileDuration.WithLabelValues(lang).Observe(time.Since(compileStart).Seconds())

	if res, ok := classifyResult(compileRes, "compile_error", time.Since(start)); !ok {
		return res
	}

	runStart := time.Now()
	runRes := sb.Execute(ctx, runCmd)
	metrics.RunDuration.WithLabelValues(lang).Observe(time.Since(runStart).Seconds())

	res, _ := classifyResult(runRes, "runtime_error", time.Since(start))
	return res
}
