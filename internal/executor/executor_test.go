package executor

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"

	"github.com/Dharshan2208/judex/internal/sandbox"
)

type fakeRunner struct {
	results  []sandbox.Result
	commands [][]string
}

func (f *fakeRunner) Execute(_ context.Context, cmd []string) sandbox.Result {
	f.commands = append(f.commands, cmd)
	if len(f.results) == 0 {
		return sandbox.Result{}
	}
	res := f.results[0]
	f.results = f.results[1:]
	return res
}

func TestPythonExecutorPassthrough(t *testing.T) {
	r := &fakeRunner{results: []sandbox.Result{{Stdout: "hello\n", Status: "success"}}}
	res := PythonExecutor{}.Execute(context.Background(), r)
	if res.Status != "success" || res.Stdout != "hello\n" {
		t.Fatalf("unexpected python result: %+v", res)
	}
	want := [][]string{{"python3", "/workspace/main.py"}}
	if !reflect.DeepEqual(r.commands, want) {
		t.Fatalf("expected commands %v, got %v", want, r.commands)
	}
}

func TestGoExecutorCompileError(t *testing.T) {
	r := &fakeRunner{results: []sandbox.Result{{Stderr: "syntax error", Status: "failed"}}}
	res := GoExecutor{}.Execute(context.Background(), r)
	if res.Status != "compile_error" {
		t.Fatalf("expected compile_error, got %+v", res)
	}
}

func TestPythonExecutorNonZeroExitAndErrors(t *testing.T) {
	t.Run("non_zero_exit", func(t *testing.T) {
		r := &fakeRunner{results: []sandbox.Result{{Stderr: "ZeroDivisionError", Status: "failed"}}}
		res := PythonExecutor{}.Execute(context.Background(), r)
		if res.Status != "runtime_error" || res.Stderr != "ZeroDivisionError" {
			t.Fatalf("expected runtime_error, got %+v", res)
		}
	})

	t.Run("timeout", func(t *testing.T) {
		r := &fakeRunner{results: []sandbox.Result{{Error: context.DeadlineExceeded, Status: "timeout"}}}
		res := PythonExecutor{}.Execute(context.Background(), r)
		if res.Status != "timeout" || res.Stderr != "execution timeout" {
			t.Fatalf("expected timeout, got %+v", res)
		}
	})

	t.Run("internal_error", func(t *testing.T) {
		r := &fakeRunner{results: []sandbox.Result{{Error: errors.New("docker failure"), Status: "failed"}}}
		res := PythonExecutor{}.Execute(context.Background(), r)
		if res.Status != "internal_error" || res.Stderr != "docker failure" {
			t.Fatalf("expected internal_error, got %+v", res)
		}
	})
}

func TestGoExecutorTimeoutOnCompile(t *testing.T) {
	r := &fakeRunner{results: []sandbox.Result{{Error: fmt.Errorf("wrapped: %w", context.DeadlineExceeded), Status: "timeout"}}}
	res := GoExecutor{}.Execute(context.Background(), r)
	if res.Status != "timeout" {
		t.Fatalf("expected timeout, got %+v", res)
	}
}

func TestJavaExecutorCompileErrorAndTimeout(t *testing.T) {
	t.Run("compile_error", func(t *testing.T) {
		r := &fakeRunner{results: []sandbox.Result{{Stderr: "javac failed", Status: "failed"}}}
		res := JavaExecutor{}.Execute(context.Background(), r)
		if res.Status != "compile_error" {
			t.Fatalf("expected compile_error, got %+v", res)
		}
	})

	t.Run("compile_timeout", func(t *testing.T) {
		r := &fakeRunner{results: []sandbox.Result{{Error: context.DeadlineExceeded, Status: "timeout"}}}
		res := JavaExecutor{}.Execute(context.Background(), r)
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
			r := &fakeRunner{results: []sandbox.Result{
				{Status: "success"},
				{Stderr: "boom", Status: "failed"},
			}}
			res := tc.exec.Execute(context.Background(), r)
			if res.Status != "runtime_error" || res.Stderr != "boom" {
				t.Fatalf("expected runtime_error, got %+v", res)
			}
		})

		t.Run(tc.name+"_run_timeout", func(t *testing.T) {
			r := &fakeRunner{results: []sandbox.Result{
				{Status: "success"},
				{Error: context.DeadlineExceeded, Status: "timeout"},
			}}
			res := tc.exec.Execute(context.Background(), r)
			if res.Status != "timeout" {
				t.Fatalf("expected timeout, got %+v", res)
			}
		})

		t.Run(tc.name+"_run_internal_error", func(t *testing.T) {
			r := &fakeRunner{results: []sandbox.Result{
				{Status: "success"},
				{Error: errors.New("exec start failed"), Status: "failed"},
			}}
			res := tc.exec.Execute(context.Background(), r)
			if res.Status != "internal_error" {
				t.Fatalf("expected internal_error, got %+v", res)
			}
		})
	}
}

func TestCompiledExecutorCommandsUseUniformWorkspaceApp(t *testing.T) {
	cases := []struct {
		name     string
		exec     Executor
		wantCmds [][]string
	}{
		{
			name: "c",
			exec: CExecutor{},
			wantCmds: [][]string{
				{"gcc", "/workspace/main.c", "-o", "/workspace/app"},
				{"/workspace/app"},
			},
		},
		{
			name: "cpp",
			exec: CppExecutor{},
			wantCmds: [][]string{
				{"g++", "/workspace/main.cpp", "-o", "/workspace/app"},
				{"/workspace/app"},
			},
		},
		{
			name: "go",
			exec: GoExecutor{},
			wantCmds: [][]string{
				{"go", "build", "-o", "/workspace/app", "/workspace/main.go"},
				{"/workspace/app"},
			},
		},
		{
			name: "java",
			exec: JavaExecutor{},
			wantCmds: [][]string{
				{"javac", "/workspace/Main.java"},
				{"java", "-cp", "/workspace", "Main"},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := &fakeRunner{results: []sandbox.Result{
				{Status: "success"},
				{Stdout: "42\n", Status: "success"},
			}}
			res := tc.exec.Execute(context.Background(), r)
			if res.Status != "success" || res.Stdout != "42\n" {
				t.Fatalf("unexpected result: %+v", res)
			}
			if !reflect.DeepEqual(r.commands, tc.wantCmds) {
				t.Fatalf("expected commands %v, got %v", tc.wantCmds, r.commands)
			}
		})
	}
}
