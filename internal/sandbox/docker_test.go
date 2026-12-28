package sandbox

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Dharshan2208/judex/tests"
)

func TestPoolAcquireTimeout(t *testing.T) {
	pm := &PoolManager{
		pools: map[string]chan *WarmContainer{
			"go": make(chan *WarmContainer),
		},
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()

	_, err := pm.Acquire(ctx, "go")
	if err == nil {
		t.Fatalf("expected acquire timeout")
	}
}

func TestPoolAcquireUnsupportedLanguage(t *testing.T) {
	pm := &PoolManager{pools: map[string]chan *WarmContainer{}}
	if _, err := pm.Acquire(context.Background(), "rust"); err == nil {
		t.Fatalf("expected unsupported language error")
	}
}

func TestPoolReleaseReturnsContainerToPool(t *testing.T) {
	fd := tests.NewFakeDocker(t)
	fd.SetExecResponse("exec-1", tests.ExecResponse{ExitCode: 0})

	pm := &PoolManager{
		cli: fd.NewClient(t),
		pools: map[string]chan *WarmContainer{
			"go": make(chan *WarmContainer, 1),
		},
	}
	container := &WarmContainer{ID: "c1", Language: "go", Image: "judex-go"}
	pm.Release(context.Background(), container)

	select {
	case got := <-pm.pools["go"]:
		if got.ID != "c1" {
			t.Fatalf("unexpected container returned: %+v", got)
		}
	default:
		t.Fatalf("expected container to be returned to pool")
	}
}

func TestSandboxUploadCodeAndExecute(t *testing.T) {
	fd := tests.NewFakeDocker(t)
	fd.SetExecResponse("exec-1", tests.ExecResponse{Stdout: "ok\n", ExitCode: 0})
	fd.SetExecResponse("exec-2", tests.ExecResponse{Stderr: "segfault\n", ExitCode: 139})
	fd.SetExecResponse("exec-3", tests.ExecResponse{Stdout: "partial\n", Hang: true})

	pm := &PoolManager{cli: fd.NewClient(t)}
	sb := &Sandbox{
		Container: &WarmContainer{ID: "ctr-1", Language: "c", Image: "judex-c"},
		Manager:   pm,
	}

	if err := sb.UploadCode(context.Background(), "main.c", "int main(){return 0;}"); err != nil {
		t.Fatalf("upload code: %v", err)
	}
	if fd.UploadedCount != 1 {
		t.Fatalf("expected 1 upload call, got %d", fd.UploadedCount)
	}

	res := sb.Execute(context.Background(), []string{"/workspace/app"})
	if res.Status != "success" || res.Stdout != "ok\n" || res.Error != nil {
		t.Fatalf("unexpected success result: %+v", res)
	}

	res = sb.Execute(context.Background(), []string{"/workspace/app"})
	if res.Status != "failed" || res.Stderr != "segfault\n" || res.Error != nil {
		t.Fatalf("unexpected non-zero exit result: %+v", res)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	res = sb.Execute(ctx, []string{"/workspace/app"})
	if !errors.Is(res.Error, context.DeadlineExceeded) || res.Status != "timeout" {
		t.Fatalf("expected timeout with DeadlineExceeded, got %+v", res)
	}
}

func TestPoolManagerSanitizeAndReplace(t *testing.T) {
	t.Run("sanitize_sync_and_cleans_dotfiles", func(t *testing.T) {
		fd := tests.NewFakeDocker(t)
		fd.SetExecResponse("exec-1", tests.ExecResponse{ExitCode: 0})

		pm := &PoolManager{
			cli: fd.NewClient(t),
			pools: map[string]chan *WarmContainer{
				"python": make(chan *WarmContainer, 1),
			},
		}

		c := &WarmContainer{ID: "ctr-orig", Language: "python", Image: "judex-python"}
		pm.Release(context.Background(), c)

		cmds := fd.SnapshotCommands()
		if len(cmds) != 1 || !strings.Contains(strings.Join(cmds[0], " "), "find /workspace /tmp -mindepth 1 -delete") {
			t.Fatalf("expected sanitize command to delete dotfiles, got %v", cmds)
		}

		select {
		case got := <-pm.pools["python"]:
			if got.ID != "ctr-orig" {
				t.Fatalf("expected ctr-orig back in pool, got %s", got.ID)
			}
		default:
			t.Fatalf("expected ctr-orig returned to pool")
		}
	})

	t.Run("sanitize_failure_replaces_and_retries", func(t *testing.T) {
		fd := tests.NewFakeDocker(t)
		fd.SetExecResponse("exec-1", tests.ExecResponse{ExitCode: 1})
		fd.SetFailures(2, 0)

		pm := &PoolManager{
			cli: fd.NewClient(t),
			pools: map[string]chan *WarmContainer{
				"python": make(chan *WarmContainer, 1),
			},
			retryBaseDelay:     5 * time.Millisecond,
			maxReplaceAttempts: 3,
		}

		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()

		old := &WarmContainer{ID: "ctr-old", Language: "python", Image: "judex-python"}
		pm.Release(ctx, old)

		select {
		case got := <-pm.pools["python"]:
			if got.ID != "ctr-1" {
				t.Fatalf("expected replacement ctr-1, got %s", got.ID)
			}
		default:
			t.Fatalf("expected replacement container in pool after retries")
		}

		removed := fd.SnapshotRemoved()
		if len(removed) != 1 || removed[0] != "ctr-old" {
			t.Fatalf("expected ctr-old to be removed, got %v", removed)
		}
	})

	t.Run("sanitize_failure_background_replenishment", func(t *testing.T) {
		fd := tests.NewFakeDocker(t)
		fd.SetExecResponse("exec-1", tests.ExecResponse{ExitCode: 1})
		fd.SetFailures(3, 0)

		pm := &PoolManager{
			cli: fd.NewClient(t),
			pools: map[string]chan *WarmContainer{
				"go": make(chan *WarmContainer, 1),
			},
			retryBaseDelay:     2 * time.Millisecond,
			maxReplaceAttempts: 2,
		}

		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()

		pm.Release(ctx, &WarmContainer{ID: "ctr-bad", Language: "go", Image: "judex-go"})

		select {
		case got := <-pm.pools["go"]:
			if got.ID != "ctr-1" {
				t.Fatalf("expected background replacement ctr-1, got %s", got.ID)
			}
		case <-ctx.Done():
			t.Fatalf("timed out waiting for background replenishment")
		}
	})

	t.Run("start_failure_removes_created_container", func(t *testing.T) {
		fd := tests.NewFakeDocker(t)
		fd.SetFailures(0, 1)

		pm := &PoolManager{cli: fd.NewClient(t)}
		_, err := pm.createWarmContainer(context.Background(), "go", "judex-go")
		if err == nil {
			t.Fatalf("expected createWarmContainer to fail when start fails")
		}

		removed := fd.SnapshotRemoved()
		if len(removed) != 1 || removed[0] != "ctr-1" {
			t.Fatalf("expected created container ctr-1 to be removed, got %v", removed)
		}
	})

	t.Run("new_pool_manager_and_close_removes_all_containers", func(t *testing.T) {
		fd := tests.NewFakeDocker(t)
		pm, err := newPoolManagerWithClient(
			context.Background(),
			fd.NewClient(t),
			2,
			map[string]string{"python": "judex-python", "go": "judex-go"},
		)
		if err != nil {
			t.Fatalf("newPoolManagerWithClient: %v", err)
		}

		if err := pm.Close(context.Background()); err != nil {
			t.Fatalf("close pool manager: %v", err)
		}
		removed := fd.SnapshotRemoved()
		if len(removed) != 4 {
			t.Fatalf("expected all 4 warm containers removed on close, got %v", removed)
		}
	})
}
