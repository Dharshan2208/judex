package main

import (
	"bytes"
	"math"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Dharshan2208/judex/internal/config"
	"github.com/Dharshan2208/judex/internal/limiter"
	"github.com/Dharshan2208/judex/internal/queue"
	"github.com/Dharshan2208/judex/internal/store"
	"github.com/Dharshan2208/judex/tests"
)

func TestNewMuxRateLimitToggle(t *testing.T) {
	body := []byte(`{"language":"python","code":"print(1)"}`)

	t.Run("rate_limit_enabled", func(t *testing.T) {
		_, client := tests.NewMiniRedisClient(t)
		mux := newMux(
			config.APIConfig{
				CORSAllowedOrigins: "*",
				RateLimitEnabled:   true,
			},
			store.NewRedisStore(client),
			queue.NewQueue(client, 100),
			queue.NewStats(client),
			limiter.NewRedisManager(client, 1, 0.001),
		)

		for i := range 2 {
			req := httptest.NewRequest(http.MethodPost, "/judex/run", bytes.NewReader(body))
			req.RemoteAddr = "198.51.100.10:1234"
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)

			wantCode := http.StatusOK
			if i == 1 {
				wantCode = http.StatusTooManyRequests
			}
			if rec.Code != wantCode {
				t.Fatalf("request %d: expected %d, got %d", i, wantCode, rec.Code)
			}
		}
	})

	t.Run("rate_limit_disabled_max_queue", func(t *testing.T) {
		_, client := tests.NewMiniRedisClient(t)
		mux := newMux(
			config.APIConfig{
				CORSAllowedOrigins: "*",
				RateLimitEnabled:   false,
			},
			store.NewRedisStore(client),
			queue.NewQueue(client, int64(math.MaxInt)),
			queue.NewStats(client),
			nil,
		)

		for i := range 25 {
			req := httptest.NewRequest(http.MethodPost, "/judex/run", bytes.NewReader(body))
			req.RemoteAddr = "198.51.100.10:1234"
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)

			if rec.Code != http.StatusOK {
				t.Fatalf("request %d: expected 200 with rate limiter disabled, got %d", i, rec.Code)
			}
		}
	})
}
