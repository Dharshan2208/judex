package sandbox

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/agiledragon/gomonkey/v2"
	"github.com/docker/docker/client"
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
	patches := gomonkey.NewPatches()
	defer patches.Reset()
	patches.ApplyMethod((*PoolManager)(nil), "Sanitize", func(*PoolManager, context.Context, *WarmContainer) error {
		return nil
	})

	pm := &PoolManager{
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

type mockExecBehavior struct {
	stdout   string
	stderr   string
	exitCode int
	hang     bool
}

type mockDockerServer struct {
	t               *testing.T
	server          *httptest.Server
	mu              sync.Mutex
	nextContainerID int
	nextExecID      int
	commands        [][]string
	execBehaviors   map[string]mockExecBehavior
	createFailures  int
	startFailures   int
	createdIDs      []string
	removedIDs      []string
	hangNotify      chan struct{}
}

func newMockDockerServer(t *testing.T) *mockDockerServer {
	t.Helper()
	m := &mockDockerServer{
		t:             t,
		execBehaviors: make(map[string]mockExecBehavior),
		hangNotify:    make(chan struct{}),
	}
	m.server = httptest.NewServer(http.HandlerFunc(m.handle))
	t.Cleanup(func() {
		close(m.hangNotify)
		m.server.Close()
	})
	return m
}

func (m *mockDockerServer) client(t *testing.T) *client.Client {
	t.Helper()
	u, err := url.Parse(m.server.URL)
	if err != nil {
		t.Fatalf("parse url: %v", err)
	}
	cli, err := client.NewClientWithOpts(
		client.WithHost("tcp://"+u.Host),
		client.WithVersion("1.44"),
	)
	if err != nil {
		t.Fatalf("create docker client: %v", err)
	}
	t.Cleanup(func() { _ = cli.Close() })
	return cli
}

func (m *mockDockerServer) handle(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Path
	switch {
	case r.Method == http.MethodPost && strings.Contains(p, "/containers/create"):
		m.mu.Lock()
		if m.createFailures > 0 {
			m.createFailures--
			m.mu.Unlock()
			http.Error(w, "create failed", http.StatusInternalServerError)
			return
		}
		m.nextContainerID++
		id := "ctr-" + strconv.Itoa(m.nextContainerID)
		m.createdIDs = append(m.createdIDs, id)
		m.mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]string{"Id": id})
	case r.Method == http.MethodPost && strings.Contains(p, "/start") && !strings.Contains(p, "/exec/"):
		m.mu.Lock()
		fail := m.startFailures > 0
		if fail {
			m.startFailures--
		}
		m.mu.Unlock()
		if fail {
			http.Error(w, "start failed", http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	case r.Method == http.MethodPost && strings.Contains(p, "/kill"):
		w.WriteHeader(http.StatusNoContent)
	case r.Method == http.MethodDelete && strings.Contains(p, "/containers/"):
		id := p[strings.LastIndex(p, "/")+1:]
		m.mu.Lock()
		m.removedIDs = append(m.removedIDs, id)
		m.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	case r.Method == http.MethodPost && strings.Contains(p, "/containers/") && strings.HasSuffix(p, "/exec"):
		var body struct {
			Cmd []string `json:"Cmd"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		m.mu.Lock()
		m.commands = append(m.commands, body.Cmd)
		m.nextExecID++
		execID := "exec-" + strconv.Itoa(m.nextExecID)
		m.mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]string{"Id": execID})
	case r.Method == http.MethodPost && strings.Contains(p, "/exec/") && strings.Contains(p, "/start"):
		execID := pathBetween(p, "/exec/", "/start")
		_, _ = io.Copy(io.Discard, r.Body)
		m.mu.Lock()
		beh := m.execBehaviors[execID]
		m.mu.Unlock()

		hj, ok := w.(http.Hijacker)
		if !ok {
			http.Error(w, "hijack unsupported", http.StatusInternalServerError)
			return
		}
		conn, bufrw, err := hj.Hijack()
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()

		_, _ = bufrw.WriteString("HTTP/1.1 101 Switching Protocols\r\nContent-Type: application/vnd.docker.multiplexed-stream\r\nConnection: Upgrade\r\nUpgrade: tcp\r\n\r\n")
		if beh.stdout != "" {
			_, _ = bufrw.Write(dockerMuxFrame(1, beh.stdout))
		}
		if beh.stderr != "" {
			_, _ = bufrw.Write(dockerMuxFrame(2, beh.stderr))
		}
		_ = bufrw.Flush()

		if beh.hang {
			buf := make([]byte, 1)
			readClosed := make(chan struct{})
			go func() {
				_, _ = conn.Read(buf)
				close(readClosed)
			}()
			select {
			case <-readClosed:
			case <-m.hangNotify:
			case <-time.After(2 * time.Second):
			}
			return
		}
		if tc, ok := conn.(*net.TCPConn); ok {
			_ = tc.CloseWrite()
		}
	case r.Method == http.MethodGet && strings.Contains(p, "/exec/") && strings.Contains(p, "/json"):
		execID := pathBetween(p, "/exec/", "/json")
		m.mu.Lock()
		beh := m.execBehaviors[execID]
		m.mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ID":       execID,
			"ExitCode": beh.exitCode,
			"Running":  false,
		})
	default:
		http.Error(w, "not found: "+r.Method+" "+p, http.StatusNotFound)
	}
}

func dockerMuxFrame(stream byte, payload string) []byte {
	data := []byte(payload)
	out := make([]byte, 8+len(data))
	out[0] = stream
	binary.BigEndian.PutUint32(out[4:8], uint32(len(data)))
	copy(out[8:], data)
	return out
}

func pathBetween(s, start, end string) string {
	i := strings.Index(s, start)
	if i < 0 {
		return ""
	}
	sub := s[i+len(start):]
	j := strings.Index(sub, end)
	if j < 0 {
		return sub
	}
	return sub[:j]
}

func TestSandboxExecuteExitCodeAndTimeout(t *testing.T) {
	mock := newMockDockerServer(t)
	mock.execBehaviors["exec-1"] = mockExecBehavior{stdout: "ok\n", exitCode: 0}
	mock.execBehaviors["exec-2"] = mockExecBehavior{stderr: "segfault\n", exitCode: 139}
	mock.execBehaviors["exec-3"] = mockExecBehavior{stdout: "partial\n", hang: true}

	pm := &PoolManager{cli: mock.client(t)}
	sb := &Sandbox{
		Container: &WarmContainer{ID: "ctr-1", Language: "c", Image: "judex-c"},
		Manager:   pm,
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
		mock := newMockDockerServer(t)
		mock.execBehaviors["exec-1"] = mockExecBehavior{exitCode: 0}

		pm := &PoolManager{
			cli: mock.client(t),
			pools: map[string]chan *WarmContainer{
				"python": make(chan *WarmContainer, 1),
			},
		}

		c := &WarmContainer{ID: "ctr-orig", Language: "python", Image: "judex-python"}
		pm.Release(context.Background(), c)

		mock.mu.Lock()
		cmds := append([][]string(nil), mock.commands...)
		mock.mu.Unlock()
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
		mock := newMockDockerServer(t)
		mock.execBehaviors["exec-1"] = mockExecBehavior{exitCode: 1}
		mock.createFailures = 2

		pm := &PoolManager{
			cli: mock.client(t),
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

		mock.mu.Lock()
		removed := append([]string(nil), mock.removedIDs...)
		mock.mu.Unlock()
		if len(removed) != 1 || removed[0] != "ctr-old" {
			t.Fatalf("expected ctr-old to be removed, got %v", removed)
		}
	})

	t.Run("sanitize_failure_background_replenishment", func(t *testing.T) {
		mock := newMockDockerServer(t)
		mock.execBehaviors["exec-1"] = mockExecBehavior{exitCode: 1}
		mock.createFailures = 3

		pm := &PoolManager{
			cli: mock.client(t),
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
		mock := newMockDockerServer(t)
		mock.startFailures = 1

		pm := &PoolManager{cli: mock.client(t)}
		_, err := pm.createWarmContainer(context.Background(), "go", "judex-go")
		if err == nil {
			t.Fatalf("expected createWarmContainer to fail when start fails")
		}

		mock.mu.Lock()
		removed := append([]string(nil), mock.removedIDs...)
		mock.mu.Unlock()
		if len(removed) != 1 || removed[0] != "ctr-1" {
			t.Fatalf("expected created container ctr-1 to be removed, got %v", removed)
		}
	})
}
