package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Dharshan2208/judex/internal/app"
	"github.com/Dharshan2208/judex/internal/models"
	"github.com/Dharshan2208/judex/internal/queue"
	"github.com/Dharshan2208/judex/internal/store"
	"github.com/Dharshan2208/judex/tests"
)

func testApp(t *testing.T, cap int64) *app.App {
	t.Helper()
	_, client := tests.NewMiniRedisClient(t)
	return &app.App{
		Redis: client,
		Queue: queue.NewQueue(client, cap),
		Store: store.NewRedisStore(client),
		Stats: queue.NewStats(client),
	}
}

func TestSubmitHandler(t *testing.T) {
	t.Run("invalid_json", func(t *testing.T) {
		application := testApp(t, 10)
		req := httptest.NewRequest(http.MethodPost, "/run", bytes.NewBufferString("{invalid"))
		rec := httptest.NewRecorder()

		SubmitHandler(application).ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400, got %d", rec.Code)
		}
	})

	t.Run("trailing_json", func(t *testing.T) {
		application := testApp(t, 10)
		req := httptest.NewRequest(http.MethodPost, "/run", bytes.NewBufferString(`{"language":"python","code":"print(1)"} garbage`))
		rec := httptest.NewRecorder()

		SubmitHandler(application).ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400, got %d", rec.Code)
		}
	})

	t.Run("body_too_large", func(t *testing.T) {
		application := testApp(t, 10)
		body, _ := json.Marshal(models.RunRequest{Language: "python", Code: strings.Repeat("a", 70<<10)})
		req := httptest.NewRequest(http.MethodPost, "/run", bytes.NewReader(body))
		rec := httptest.NewRecorder()

		SubmitHandler(application).ServeHTTP(rec, req)
		if rec.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("expected 413, got %d", rec.Code)
		}
	})

	t.Run("unsupported_language", func(t *testing.T) {
		application := testApp(t, 10)
		body, _ := json.Marshal(models.RunRequest{Language: "rust", Code: "fn main() {}"})
		req := httptest.NewRequest(http.MethodPost, "/run", bytes.NewReader(body))
		rec := httptest.NewRecorder()

		SubmitHandler(application).ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400, got %d", rec.Code)
		}
	})

	t.Run("empty_language", func(t *testing.T) {
		application := testApp(t, 10)
		body, _ := json.Marshal(models.RunRequest{Language: "", Code: "print(1)"})
		req := httptest.NewRequest(http.MethodPost, "/run", bytes.NewReader(body))
		rec := httptest.NewRecorder()

		SubmitHandler(application).ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400, got %d", rec.Code)
		}
	})

	t.Run("empty_code", func(t *testing.T) {
		application := testApp(t, 10)
		body, _ := json.Marshal(models.RunRequest{Language: "python", Code: "   "})
		req := httptest.NewRequest(http.MethodPost, "/run", bytes.NewReader(body))
		rec := httptest.NewRecorder()

		SubmitHandler(application).ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400, got %d", rec.Code)
		}
	})

	t.Run("queue_full", func(t *testing.T) {
		application := testApp(t, 0)
		body, _ := json.Marshal(models.RunRequest{Language: "python", Code: "print(1)"})
		req := httptest.NewRequest(http.MethodPost, "/run", bytes.NewReader(body))
		rec := httptest.NewRecorder()

		SubmitHandler(application).ServeHTTP(rec, req)
		if rec.Code != http.StatusTooManyRequests {
			t.Fatalf("expected 429, got %d", rec.Code)
		}
	})

	t.Run("success", func(t *testing.T) {
		application := testApp(t, 10)
		body, _ := json.Marshal(models.RunRequest{Language: "python", Code: "print(1)"})
		req := httptest.NewRequest(http.MethodPost, "/run", bytes.NewReader(body))
		rec := httptest.NewRecorder()

		SubmitHandler(application).ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d", rec.Code)
		}

		var resp models.SubmitResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("decode response: %v", err)
		}
		if resp.JobID == "" || resp.Status != "pending" {
			t.Fatalf("unexpected submit response: %+v", resp)
		}
	})
}

func TestResultHandlerAndHealth(t *testing.T) {
	application := testApp(t, 10)
	job := tests.NewJob("job-1", "go", "completed")
	if err := application.Store.Add(context.Background(), job); err != nil {
		t.Fatalf("seed job: %v", err)
	}
	if err := application.Stats.IncSubmitted(context.Background()); err != nil {
		t.Fatalf("seed submitted: %v", err)
	}
	if err := application.Stats.IncCompleted(context.Background()); err != nil {
		t.Fatalf("seed completed: %v", err)
	}

	t.Run("result_invalid_id", func(t *testing.T) {
		for _, target := range []string{"/judex/result/", "/judex/result/a/b"} {
			req := httptest.NewRequest(http.MethodGet, target, nil)
			rec := httptest.NewRecorder()
			ResultHandler(application).ServeHTTP(rec, req)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("expected 400 for %s, got %d", target, rec.Code)
			}
		}
	})

	t.Run("result_not_found", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/judex/result/missing", nil)
		rec := httptest.NewRecorder()
		ResultHandler(application).ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("expected 404, got %d", rec.Code)
		}
	})

	t.Run("result_found", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/judex/result/job-1", nil)
		rec := httptest.NewRecorder()
		ResultHandler(application).ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d", rec.Code)
		}
	})

	t.Run("health", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/health", nil)
		rec := httptest.NewRecorder()
		HealthHandler(application).ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d", rec.Code)
		}

		var resp models.HealthResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("decode health response: %v", err)
		}
		if resp.Submitted != 1 || resp.Completed != 1 {
			t.Fatalf("unexpected health counts: %+v", resp)
		}
	})
}

func TestHandlersRedisErrors(t *testing.T) {
	mr, client := tests.NewMiniRedisClient(t)
	application := &app.App{
		Redis: client,
		Queue: queue.NewQueue(client, 10),
		Store: store.NewRedisStore(client),
		Stats: queue.NewStats(client),
	}
	mr.Close()

	t.Run("submit_store_error_500", func(t *testing.T) {
		body, _ := json.Marshal(models.RunRequest{Language: "python", Code: "print(1)"})
		req := httptest.NewRequest(http.MethodPost, "/judex/run", bytes.NewReader(body))
		rec := httptest.NewRecorder()
		SubmitHandler(application).ServeHTTP(rec, req)
		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("expected 500, got %d", rec.Code)
		}
	})

	t.Run("result_store_error_500", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/judex/result/job-1", nil)
		rec := httptest.NewRecorder()
		ResultHandler(application).ServeHTTP(rec, req)
		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("expected 500, got %d", rec.Code)
		}
	})

	t.Run("health_redis_error_503", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/health", nil)
		rec := httptest.NewRecorder()
		HealthHandler(application).ServeHTTP(rec, req)
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("expected 503, got %d", rec.Code)
		}
	})
}
