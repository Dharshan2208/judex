package middleware

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Dharshan2208/judex/internal/logutil"
)

type stubRateLimiter struct {
	allowed bool
	err     error
	lastKey string
}

func (s *stubRateLimiter) Allow(_ context.Context, key string) (bool, error) {
	s.lastKey = key
	return s.allowed, s.err
}

func TestRateLimitMiddleware(t *testing.T) {
	t.Run("allowed", func(t *testing.T) {
		rl := &stubRateLimiter{allowed: true}
		called := false
		h := RateLimit(rl)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			called = true
			w.WriteHeader(http.StatusOK)
		}))

		req := httptest.NewRequest(http.MethodPost, "/judex/run", nil)
		req.RemoteAddr = "203.0.113.5:4321"
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)

		if !called || rec.Code != http.StatusOK || rl.lastKey != "203.0.113.5" {
			t.Fatalf("unexpected allowed result: called=%v code=%d key=%q", called, rec.Code, rl.lastKey)
		}
	})

	t.Run("denied_429", func(t *testing.T) {
		rl := &stubRateLimiter{allowed: false}
		h := RateLimit(rl)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			t.Fatal("next handler should not run when rate limited")
		}))

		req := httptest.NewRequest(http.MethodPost, "/judex/run", nil)
		req.RemoteAddr = "203.0.113.5:4321"
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)

		if rec.Code != http.StatusTooManyRequests {
			t.Fatalf("expected 429, got %d", rec.Code)
		}
	})

	t.Run("backend_error_503", func(t *testing.T) {
		rl := &stubRateLimiter{err: errors.New("redis down")}
		h := RateLimit(rl)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			t.Fatal("next handler should not run when limiter fails")
		}))

		req := httptest.NewRequest(http.MethodPost, "/judex/run", nil)
		req.RemoteAddr = "203.0.113.5:4321"
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)

		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("expected 503, got %d", rec.Code)
		}
	})
}

func TestCORSMiddleware(t *testing.T) {
	t.Run("preflight_options", func(t *testing.T) {
		h := CORS(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			t.Fatal("next should not be called on OPTIONS")
		}))

		req := httptest.NewRequest(http.MethodOptions, "/judex/run", nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)

		if rec.Code != http.StatusNoContent {
			t.Fatalf("expected 204, got %d", rec.Code)
		}
		if rec.Header().Get("Access-Control-Allow-Origin") != "*" {
			t.Fatalf("missing CORS origin header")
		}
	})

	t.Run("custom_origins", func(t *testing.T) {
		h := CORSWithOrigins("https://judex.example")(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
		}))

		req := httptest.NewRequest(http.MethodGet, "/health", nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)

		if rec.Header().Get("Access-Control-Allow-Origin") != "https://judex.example" {
			t.Fatalf("expected custom origin header, got %q", rec.Header().Get("Access-Control-Allow-Origin"))
		}
	})

	t.Run("passes_through_post", func(t *testing.T) {
		called := false
		h := CORS(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			called = true
			w.WriteHeader(http.StatusOK)
		}))

		req := httptest.NewRequest(http.MethodPost, "/judex/run", nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)

		if !called || rec.Code != http.StatusOK {
			t.Fatalf("expected next called and 200, got called=%v code=%d", called, rec.Code)
		}
	})
}

func TestRequestIDMiddleware(t *testing.T) {
	t.Run("generates_when_absent", func(t *testing.T) {
		var ctxID string
		h := RequestID(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctxID = logutil.GetRequestID(r.Context())
			w.WriteHeader(http.StatusOK)
		}))

		req := httptest.NewRequest(http.MethodGet, "/health", nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)

		hdrID := rec.Header().Get("X-Request-ID")
		if hdrID == "" || ctxID != hdrID {
			t.Fatalf("expected matching generated X-Request-ID, hdr=%q ctx=%q", hdrID, ctxID)
		}
	})

	t.Run("preserves_incoming", func(t *testing.T) {
		var ctxID string
		h := RequestID(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctxID = logutil.GetRequestID(r.Context())
		}))

		req := httptest.NewRequest(http.MethodGet, "/health", nil)
		req.Header.Set("X-Request-ID", "req-abc")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)

		if rec.Header().Get("X-Request-ID") != "req-abc" || ctxID != "req-abc" {
			t.Fatalf("expected req-abc preserved, hdr=%q ctx=%q", rec.Header().Get("X-Request-ID"), ctxID)
		}
	})
}

func TestLoggingMiddleware(t *testing.T) {
	h := Logging(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte("ok"))
	}))

	req := httptest.NewRequest(http.MethodPost, "/judex/run", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusCreated || rec.Body.String() != "ok" {
		t.Fatalf("unexpected response code=%d body=%q", rec.Code, rec.Body.String())
	}
}
