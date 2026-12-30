package benchmarks

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"testing"

	"github.com/Dharshan2208/judex/internal/handler"
	"github.com/Dharshan2208/judex/internal/models"
	"github.com/Dharshan2208/judex/internal/queue"
	"github.com/Dharshan2208/judex/internal/store"
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

func TestMain(m *testing.M) {
	slog.SetDefault(slog.New(slog.NewTextHandler(io.Discard, nil)))
	os.Exit(m.Run())
}

func setupBenchRedis(b *testing.B) *redis.Client {
	b.Helper()
	if addr := os.Getenv("BENCH_REDIS_ADDR"); addr != "" {
		client := redis.NewClient(&redis.Options{Addr: addr})
		if err := client.Ping(context.Background()).Err(); err != nil {
			b.Fatalf("connect BENCH_REDIS_ADDR %s: %v", addr, err)
		}
		b.Cleanup(func() { _ = client.Close() })
		return client
	}

	mr, err := miniredis.Run()
	if err != nil {
		b.Fatalf("start miniredis: %v", err)
	}
	client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	b.Cleanup(func() {
		_ = client.Close()
		mr.Close()
	})
	return client
}

func TestBenchmarkPayloadsValid(t *testing.T) {
	langs := []string{"python", "c", "cpp", "go", "java"}
	for _, lang := range langs {
		t.Run(lang, func(t *testing.T) {
			raw, err := os.ReadFile(filepath.Join("payloads", lang+".json"))
			if err != nil {
				t.Fatalf("read payload %s: %v", lang, err)
			}
			var req models.RunRequest
			if err := json.Unmarshal(raw, &req); err != nil {
				t.Fatalf("decode payload %s: %v", lang, err)
			}
			if req.Language != lang || !models.IsSupportedLanguage(req.Language) || len(req.Code) == 0 {
				t.Fatalf("invalid payload %s: %+v", lang, req)
			}
		})
	}
}

func BenchmarkSubmitHandler(b *testing.B) {
	client := setupBenchRedis(b)
	s := store.NewRedisStore(client)
	q := queue.NewQueue(client, int64(math.MaxInt))
	stats := queue.NewStats(client)
	h := handler.SubmitHandler(s, q, stats)

	payload, err := os.ReadFile(filepath.Join("payloads", "python.json"))
	if err != nil {
		b.Fatalf("read python payload: %v", err)
	}

	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			req := httptest.NewRequest(http.MethodPost, "/judex/run", bytes.NewReader(payload))
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				b.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
			}
		}
	})
}

func BenchmarkResultHandler(b *testing.B) {
	client := setupBenchRedis(b)
	s := store.NewRedisStore(client)
	job := &models.Job{
		ID:       "bench-result-1",
		Language: "python",
		Code:     "print(1)",
		Status:   "completed",
		Result: models.RunResponse{
			Stdout:        "1\n",
			Status:        "success",
			Language:      "python",
			ExecutionTime: 12,
		},
	}
	if err := s.Add(context.Background(), job); err != nil {
		b.Fatalf("seed job: %v", err)
	}
	h := handler.ResultHandler(s)

	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			req := httptest.NewRequest(http.MethodGet, "/judex/result/bench-result-1", nil)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				b.Fatalf("expected 200, got %d", rec.Code)
			}
		}
	})
}

func BenchmarkHealthHandler(b *testing.B) {
	client := setupBenchRedis(b)
	q := queue.NewQueue(client, int64(math.MaxInt))
	stats := queue.NewStats(client)
	h := handler.HealthHandler(q, stats)

	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			req := httptest.NewRequest(http.MethodGet, "/health", nil)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				b.Fatalf("expected 200, got %d", rec.Code)
			}
		}
	})
}

func BenchmarkQueuePushClaimAck(b *testing.B) {
	client := setupBenchRedis(b)
	q := queue.NewQueue(client, int64(math.MaxInt))
	ctx := context.Background()
	var id atomic.Int64

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		n := id.Add(1)
		job := &models.Job{
			ID:       "bench-" + strconv.FormatInt(n, 10),
			Language: "python",
			Code:     "print(1)",
			Status:   "pending",
		}
		ok, err := q.TryPush(ctx, job)
		if err != nil || !ok {
			b.Fatalf("push failed: ok=%v err=%v", ok, err)
		}
		claimed := q.Claim(ctx)
		if claimed == nil {
			b.Fatal("expected claimed job")
		}
		if err := q.Ack(ctx, claimed.Raw); err != nil {
			b.Fatalf("ack failed: %v", err)
		}
	}
}
