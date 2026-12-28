package executor

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/Dharshan2208/judex/internal/sandbox"
	"github.com/agiledragon/gomonkey/v2"
)

func newSandbox() *sandbox.Sandbox { return &sandbox.Sandbox{} }

func TestPythonExecutorPassthrough(t *testing.T) {
	patches := gomonkey.NewPatches()
	defer patches.Reset()
	patches.ApplyMethod(reflectTypeSandbox(), "Execute", func(*sandbox.Sandbox, context.Context, []string) sandbox.Result {
		return sandbox.Result{Stdout: "hello\n", Status: "success"}
	})

	res := PythonExecutor{}.Execute(context.Background(), newSandbox())
	if res.Status != "success" || res.Stdout != "hello\n" {
		t.Fatalf("unexpected python result: %+v", res)
	}
}

func TestGoExecutorCompileError(t *testing.T) {
	patches := gomonkey.NewPatches()
	defer patches.Reset()
	patches.ApplyMethodSeq(reflectTypeSandbox(), "Execute", []gomonkey.OutputCell{
		{Values: gomonkey.Params{sandbox.Result{Stderr: "syntax error", Status: "failed"}}},
	})

	res := GoExecutor{}.Execute(context.Background(), newSandbox())
	if res.Status != "compile_error" {
		t.Fatalf("expected compile_error, got %+v", res)
	}
}

func TestPythonExecutorNonZeroExitAndErrors(t *testing.T) {
	t.Run("non_zero_exit", func(t *testing.T) {
		patches := gomonkey.NewPatches()
		defer patches.Reset()
		patches.ApplyMethod(reflectTypeSandbox(), "Execute", func(*sandbox.Sandbox, context.Context, []string) sandbox.Result {
			return sandbox.Result{Stderr: "ZeroDivisionError", Status: "failed"}
		})

		res := PythonExecutor{}.Execute(context.Background(), newSandbox())
		if res.Status != "runtime_error" || res.Stderr != "ZeroDivisionError" {
			t.Fatalf("expected runtime_error, got %+v", res)
		}
	})

	t.Run("timeout", func(t *testing.T) {
		patches := gomonkey.NewPatches()
		defer patches.Reset()
		patches.ApplyMethod(reflectTypeSandbox(), "Execute", func(*sandbox.Sandbox, context.Context, []string) sandbox.Result {
			return sandbox.Result{Error: context.DeadlineExceeded, Status: "timeout"}
		})

		res := PythonExecutor{}.Execute(context.Background(), newSandbox())
		if res.Status != "timeout" || res.Stderr != "execution timeout" {
			t.Fatalf("expected timeout, got %+v", res)
		}
	})

	t.Run("internal_error", func(t *testing.T) {
		patches := gomonkey.NewPatches()
		defer patches.Reset()
		patches.ApplyMethod(reflectTypeSandbox(), "Execute", func(*sandbox.Sandbox, context.Context, []string) sandbox.Result {
			return sandbox.Result{Error: errors.New("docker failure"), Status: "failed"}
		})

		res := PythonExecutor{}.Execute(context.Background(), newSandbox())
		if res.Status != "internal_error" || res.Stderr != "docker failure" {
			t.Fatalf("expected internal_error, got %+v", res)
		}
	})
}

func TestGoExecutorTimeoutOnCompile(t *testing.T) {
	patches := gomonkey.NewPatches()
	defer patches.Reset()
	patches.ApplyMethodSeq(reflectTypeSandbox(), "Execute", []gomonkey.OutputCell{
		{Values: gomonkey.Params{sandbox.Result{Error: fmt.Errorf("wrapped: %w", context.DeadlineExceeded), Status: "timeout"}}},
	})

	res := GoExecutor{}.Execute(context.Background(), newSandbox())
	if res.Status != "timeout" {
		t.Fatalf("expected timeout, got %+v", res)
	}
}

func TestJavaExecutorCompileErrorAndTimeout(t *testing.T) {
	t.Run("compile_error", func(t *testing.T) {
		patches := gomonkey.NewPatches()
		defer patches.Reset()
		patches.ApplyMethodSeq(reflectTypeSandbox(), "Execute", []gomonkey.OutputCell{
			{Values: gomonkey.Params{sandbox.Result{Stderr: "javac failed", Status: "failed"}}},
		})

		res := JavaExecutor{}.Execute(context.Background(), newSandbox())
		if res.Status != "compile_error" {
			t.Fatalf("expected compile_error, got %+v", res)
		}
	})

	t.Run("compile_timeout", func(t *testing.T) {
		patches := gomonkey.NewPatches()
		defer patches.Reset()
		patches.ApplyMethodSeq(reflectTypeSandbox(), "Execute", []gomonkey.OutputCell{
			{Values: gomonkey.Params{sandbox.Result{Error: context.DeadlineExceeded, Status: "timeout"}}},
		})

		res := JavaExecutor{}.Execute(context.Background(), newSandbox())
		if res.Status != "timeout" {
			t.Fatalf("expected timeout, got %+v", res)
		}
	})
}

func TestCompiledExecutorsNonZeroExitAndErrors(t *testing.T) {
	executors := []struct {
		name string
		exec Executor
	}{
		{name: "c", exec: CExecutor{}},
		{name: "cpp", exec: CppExecutor{}},
		{name: "go", exec: GoExecutor{}},
		{name: "java", exec: JavaExecutor{}},
	}

	for _, tc := range executors {
		t.Run(tc.name+"_non_zero_exit", func(t *testing.T) {
			patches := gomonkey.NewPatches()
			defer patches.Reset()
			patches.ApplyMethodSeq(reflectTypeSandbox(), "Execute", []gomonkey.OutputCell{
				{Values: gomonkey.Params{sandbox.Result{Status: "success"}}},
				{Values: gomonkey.Params{sandbox.Result{Stderr: "boom", Status: "failed"}}},
			})

			res := tc.exec.Execute(context.Background(), newSandbox())
			if res.Status != "runtime_error" || res.Stderr != "boom" {
				t.Fatalf("expected runtime_error, got %+v", res)
			}
		})

		t.Run(tc.name+"_run_timeout", func(t *testing.T) {
			patches := gomonkey.NewPatches()
			defer patches.Reset()
			patches.ApplyMethodSeq(reflectTypeSandbox(), "Execute", []gomonkey.OutputCell{
				{Values: gomonkey.Params{sandbox.Result{Status: "success"}}},
				{Values: gomonkey.Params{sandbox.Result{Error: context.DeadlineExceeded, Status: "timeout"}}},
			})

			res := tc.exec.Execute(context.Background(), newSandbox())
			if res.Status != "timeout" {
				t.Fatalf("expected timeout, got %+v", res)
			}
		})

		t.Run(tc.name+"_run_internal_error", func(t *testing.T) {
			patches := gomonkey.NewPatches()
			defer patches.Reset()
			patches.ApplyMethodSeq(reflectTypeSandbox(), "Execute", []gomonkey.OutputCell{
				{Values: gomonkey.Params{sandbox.Result{Status: "success"}}},
				{Values: gomonkey.Params{sandbox.Result{Error: errors.New("exec start failed"), Status: "failed"}}},
			})

			res := tc.exec.Execute(context.Background(), newSandbox())
			if res.Status != "internal_error" {
				t.Fatalf("expected internal_error, got %+v", res)
			}
		})
	}
}

func TestCExecutorSuccess(t *testing.T) {
	patches := gomonkey.NewPatches()
	defer patches.Reset()
	patches.ApplyMethodSeq(reflectTypeSandbox(), "Execute", []gomonkey.OutputCell{
		{Values: gomonkey.Params{sandbox.Result{Status: "success"}}},
		{Values: gomonkey.Params{sandbox.Result{Stdout: "42\n", Status: "success"}}},
	})

	res := CExecutor{}.Execute(context.Background(), newSandbox())
	if res.Status != "success" || res.Stdout != "42\n" {
		t.Fatalf("unexpected c executor result: %+v", res)
	}
}

func reflectTypeSandbox() interface{} {
	return (*sandbox.Sandbox)(nil)
}
