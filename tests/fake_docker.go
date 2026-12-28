package tests

import (
	"encoding/binary"
	"encoding/json"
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

	"github.com/docker/docker/client"
)

type ExecResponse struct {
	Stdout   string
	Stderr   string
	ExitCode int
	Hang     bool
}

type FakeDocker struct {
	t *testing.T

	mu              sync.Mutex
	nextContainerID int
	nextExecID      int
	Commands        [][]string
	ExecResponses   map[string]ExecResponse
	FailStartExec   map[string]bool
	CreateFailures  int
	StartFailures   int
	CreatedIDs      []string
	RemovedIDs      []string
	UploadedCount   int

	hangNotify chan struct{}
	server     *httptest.Server
}

func NewFakeDocker(t *testing.T) *FakeDocker {
	t.Helper()
	fd := &FakeDocker{
		t:             t,
		ExecResponses: make(map[string]ExecResponse),
		FailStartExec: make(map[string]bool),
		hangNotify:    make(chan struct{}),
	}

	fd.server = httptest.NewServer(http.HandlerFunc(fd.handle))
	t.Cleanup(func() {
		close(fd.hangNotify)
		fd.server.Close()
	})
	return fd
}

func (f *FakeDocker) NewClient(t *testing.T) *client.Client {
	t.Helper()
	u, err := url.Parse(f.server.URL)
	if err != nil {
		t.Fatalf("parse server url: %v", err)
	}
	cli, err := client.NewClientWithOpts(
		client.WithHost("tcp://"+u.Host),
		client.WithVersion("1.44"),
	)
	if err != nil {
		t.Fatalf("new docker client: %v", err)
	}
	t.Cleanup(func() { _ = cli.Close() })
	return cli
}

func (f *FakeDocker) SetExecResponse(execID string, resp ExecResponse) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ExecResponses[execID] = resp
}

func (f *FakeDocker) SetFailures(createFailures, startFailures int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.CreateFailures = createFailures
	f.StartFailures = startFailures
}

func (f *FakeDocker) SnapshotCommands() [][]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([][]string, len(f.Commands))
	copy(out, f.Commands)
	return out
}

func (f *FakeDocker) SnapshotRemoved() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]string, len(f.RemovedIDs))
	copy(out, f.RemovedIDs)
	return out
}

func (f *FakeDocker) handle(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Path
	switch {
	case r.Method == http.MethodPost && strings.Contains(p, "/containers/create"):
		f.mu.Lock()
		if f.CreateFailures > 0 {
			f.CreateFailures--
			f.mu.Unlock()
			http.Error(w, "create failed", http.StatusInternalServerError)
			return
		}
		f.nextContainerID++
		id := "ctr-" + strconv.Itoa(f.nextContainerID)
		f.CreatedIDs = append(f.CreatedIDs, id)
		f.mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]string{"Id": id})
		return
	case r.Method == http.MethodPost && strings.Contains(p, "/start") && !strings.Contains(p, "/exec/"):
		f.mu.Lock()
		fail := f.StartFailures > 0
		if fail {
			f.StartFailures--
		}
		f.mu.Unlock()
		if fail {
			http.Error(w, "start failed", http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	case r.Method == http.MethodPut && strings.Contains(p, "/archive"):
		_, _ = io.Copy(io.Discard, r.Body)
		f.mu.Lock()
		f.UploadedCount++
		f.mu.Unlock()
		w.WriteHeader(http.StatusOK)
		return
	case r.Method == http.MethodDelete && strings.Contains(p, "/containers/"):
		id := p[strings.LastIndex(p, "/")+1:]
		f.mu.Lock()
		f.RemovedIDs = append(f.RemovedIDs, id)
		f.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
		return
	case r.Method == http.MethodPost && strings.Contains(p, "/kill"):
		w.WriteHeader(http.StatusNoContent)
		return
	case r.Method == http.MethodPost && strings.Contains(p, "/containers/") && strings.HasSuffix(p, "/exec"):
		f.handleExecCreate(w, r)
		return
	case r.Method == http.MethodPost && strings.Contains(p, "/exec/") && strings.Contains(p, "/start"):
		f.handleExecStart(w, r)
		return
	case r.Method == http.MethodGet && strings.Contains(p, "/exec/") && strings.Contains(p, "/json"):
		f.handleExecInspect(w, r)
		return
	default:
		http.Error(w, "not implemented: "+r.Method+" "+p, http.StatusNotFound)
	}
}

func (f *FakeDocker) handleExecCreate(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Cmd []string `json:"Cmd"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)

	f.mu.Lock()
	defer f.mu.Unlock()

	f.Commands = append(f.Commands, body.Cmd)
	f.nextExecID++
	execID := "exec-" + strconv.Itoa(f.nextExecID)
	if _, ok := f.ExecResponses[execID]; !ok {
		f.ExecResponses[execID] = ExecResponse{ExitCode: 0}
	}
	_ = json.NewEncoder(w).Encode(map[string]string{"Id": execID})
}

func (f *FakeDocker) handleExecStart(w http.ResponseWriter, r *http.Request) {
	execID := pathSegmentBetween(r.URL.Path, "/exec/", "/start")
	_, _ = io.Copy(io.Discard, r.Body)

	f.mu.Lock()
	resp := f.ExecResponses[execID]
	fail := f.FailStartExec[execID]
	f.mu.Unlock()
	if fail {
		http.Error(w, "exec start failed", http.StatusInternalServerError)
		return
	}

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
	if resp.Stdout != "" {
		_, _ = bufrw.Write(muxStream(1, resp.Stdout))
	}
	if resp.Stderr != "" {
		_, _ = bufrw.Write(muxStream(2, resp.Stderr))
	}
	_ = bufrw.Flush()

	if resp.Hang {
		buf := make([]byte, 1)
		readClosed := make(chan struct{})
		go func() {
			_, _ = conn.Read(buf)
			close(readClosed)
		}()
		select {
		case <-readClosed:
		case <-f.hangNotify:
		case <-time.After(2 * time.Second):
		}
		return
	}
	if tc, ok := conn.(*net.TCPConn); ok {
		_ = tc.CloseWrite()
	}
}

func (f *FakeDocker) handleExecInspect(w http.ResponseWriter, r *http.Request) {
	execID := pathSegmentBetween(r.URL.Path, "/exec/", "/json")

	f.mu.Lock()
	resp := f.ExecResponses[execID]
	f.mu.Unlock()

	_ = json.NewEncoder(w).Encode(map[string]any{
		"ID":       execID,
		"ExitCode": resp.ExitCode,
		"Running":  false,
	})
}

func muxStream(stream byte, payload string) []byte {
	if payload == "" {
		return nil
	}

	data := []byte(payload)
	out := make([]byte, 8+len(data))
	out[0] = stream
	binary.BigEndian.PutUint32(out[4:8], uint32(len(data)))
	copy(out[8:], data)
	return out
}

func pathSegmentBetween(path, start, end string) string {
	i := strings.Index(path, start)
	if i < 0 {
		return ""
	}
	sub := path[i+len(start):]
	j := strings.Index(sub, end)
	if j < 0 {
		return sub
	}
	return sub[:j]
}
