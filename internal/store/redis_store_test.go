package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Dharshan2208/judex/internal/models"
	"github.com/Dharshan2208/judex/tests"
)

func TestRedisStoreAddGetUpdateDelete(t *testing.T) {
	mr, client := tests.NewMiniRedisClient(t)
	s := NewRedisStore(client)

	if _, err := s.Get(context.Background(), "missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound for missing key, got %v", err)
	}

	job := tests.NewJob("job-1", "python", "pending")
	if err := s.Add(context.Background(), job); err != nil {
		t.Fatalf("add job: %v", err)
	}

	stored, err := s.Get(context.Background(), job.ID)
	if err != nil {
		t.Fatalf("expected job in store, got %v", err)
	}
	if stored.Status != "pending" {
		t.Fatalf("unexpected status: %s", stored.Status)
	}

	job.Status = "completed"
	if err := s.Update(context.Background(), job); err != nil {
		t.Fatalf("update job: %v", err)
	}

	stored, err = s.Get(context.Background(), job.ID)
	if err != nil || stored.Status != "completed" {
		t.Fatalf("expected updated job, got err=%v stored=%+v", err, stored)
	}

	if err := s.Delete(context.Background(), job.ID); err != nil {
		t.Fatalf("delete job: %v", err)
	}
	if _, err := s.Get(context.Background(), job.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound after delete, got %v", err)
	}

	mr.Close()
	if err := s.Add(context.Background(), job); err == nil {
		t.Fatalf("expected add error when redis closed")
	}
	if _, err := s.Get(context.Background(), job.ID); err == nil || errors.Is(err, ErrNotFound) {
		t.Fatalf("expected connection error when redis closed, got %v", err)
	}
	if err := s.Update(context.Background(), job); err == nil {
		t.Fatalf("expected update error when redis closed")
	}
	if err := s.Delete(context.Background(), job.ID); err == nil {
		t.Fatalf("expected delete error when redis closed")
	}
}

func TestRedisStoreGetInvalidPayload(t *testing.T) {
	_, client := tests.NewMiniRedisClient(t)
	s := NewRedisStore(client)

	tests.MustSetRaw(t, client, "job:bad", "{not-json")
	if _, err := s.Get(context.Background(), "bad"); err == nil || errors.Is(err, ErrNotFound) {
		t.Fatalf("expected unmarshal error, got %v", err)
	}
}

func TestRedisStoreCleanup(t *testing.T) {
	_, client := tests.NewMiniRedisClient(t)
	s := NewRedisStore(client)

	now := time.Now()
	jobs := []*models.Job{
		{ID: "old-done", Status: "completed", CreatedAt: now.Add(-2 * time.Hour), CompletedAt: now.Add(-2 * time.Hour)},
		{ID: "new-done", Status: "completed", CreatedAt: now.Add(-2 * time.Hour), CompletedAt: now.Add(-1 * time.Minute)},
		{ID: "running", Status: "running", CreatedAt: now.Add(-2 * time.Hour)},
	}
	for _, j := range jobs {
		if err := s.Add(context.Background(), j); err != nil {
			t.Fatalf("seed job %s: %v", j.ID, err)
		}
	}
	tests.MustSetRaw(t, client, "job:invalid", "{invalid")

	removed, err := s.Cleanup(context.Background(), 30*time.Minute)
	if err != nil {
		t.Fatalf("cleanup error: %v", err)
	}
	if removed != 1 {
		t.Fatalf("expected 1 cleanup removal, got %d", removed)
	}

	if _, err := s.Get(context.Background(), "old-done"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected old completed job to be removed, got %v", err)
	}
	if _, err := s.Get(context.Background(), "new-done"); err != nil {
		t.Fatalf("expected recently completed job to remain, got %v", err)
	}
	if _, err := s.Get(context.Background(), "running"); err != nil {
		t.Fatalf("expected running job to remain, got %v", err)
	}
}
