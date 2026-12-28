package worker

import (
	"context"
	"errors"
	"testing"

	"github.com/Dharshan2208/judex/internal/queue"
	"github.com/Dharshan2208/judex/internal/sandbox"
	"github.com/Dharshan2208/judex/internal/store"
	"github.com/Dharshan2208/judex/tests"
)

type fakePool struct {
	acquireErr    error
	uploadErr     error
	results       []sandbox.Result
	acquireCalled bool
	releaseCalled bool
	uploadedFile  string
	commands      [][]string
}

func (f *fakePool) Acquire(_ context.Context, lang string) (*sandbox.WarmContainer, error) {
	f.acquireCalled = true
	if f.acquireErr != nil {
		return nil, f.acquireErr
	}
	return &sandbox.WarmContainer{ID: "c1", Language: lang, Image: "judex-" + lang}, nil
}

func (f *fakePool) Release(_ context.Context, _ *sandbox.WarmContainer) {
	f.releaseCalled = true
}

func (f *fakePool) UploadCode(_ context.Context, _ *sandbox.WarmContainer, filename, _ string) error {
	f.uploadedFile = filename
	return f.uploadErr
}

func (f *fakePool) Execute(_ context.Context, _ *sandbox.WarmContainer, command []string) sandbox.Result {
	f.commands = append(f.commands, command)
	if len(f.results) == 0 {
		return sandbox.Result{Status: "success"}
	}
	res := f.results[0]
	f.results = f.results[1:]
	return res
}

func TestWorkerProcessSuccess(t *testing.T) {
	_, client := tests.NewMiniRedisClient(t)
	q := queue.NewQueue(client, 10)
	s := store.NewRedisStore(client)
	stats := queue.NewStats(client)
	pm := &fakePool{
		results: []sandbox.Result{{Stdout: "done\n", Status: "success"}},
	}

	w := NewWorker(1, q, s, stats, pm)
	job := tests.NewJob("job-success", "python", "pending")
	_ = s.Add(context.Background(), job)

	w.Process(job)

	got, err := s.Get(context.Background(), job.ID)
	if err != nil {
		t.Fatalf("job missing after process: %v", err)
	}
	if got.Status != "completed" || got.Result.Stdout != "done\n" {
		t.Fatalf("unexpected job result: %+v", got)
	}
	if !pm.releaseCalled || pm.uploadedFile != "main.py" {
		t.Fatalf("expected releaseCalled=true uploadedFile=main.py, got release=%v file=%q", pm.releaseCalled, pm.uploadedFile)
	}
	_, completed, failed, err := stats.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("stats snapshot: %v", err)
	}
	if completed != 1 || failed != 0 {
		t.Fatalf("unexpected stats completed=%d failed=%d", completed, failed)
	}
}

func TestWorkerProcessUnsupportedLanguage(t *testing.T) {
	_, client := tests.NewMiniRedisClient(t)
	q := queue.NewQueue(client, 10)
	s := store.NewRedisStore(client)
	stats := queue.NewStats(client)
	pm := &fakePool{acquireErr: context.DeadlineExceeded}

	w := NewWorker(1, q, s, stats, pm)
	job := tests.NewJob("job-unsupported", "rust", "pending")
	_ = s.Add(context.Background(), job)

	w.Process(job)

	if pm.acquireCalled {
		t.Fatalf("expected Acquire not to be called for unsupported language")
	}
	got, _ := s.Get(context.Background(), job.ID)
	if got.Status != "unsupported language" {
		t.Fatalf("expected unsupported language, got %s", got.Status)
	}
	if got.CompletedAt.IsZero() {
		t.Fatalf("expected CompletedAt to be set on failed job")
	}
	_, _, failed, err := stats.Snapshot(context.Background())
	if err != nil || failed != 1 {
		t.Fatalf("expected failed=1 err=nil, got failed=%d err=%v", failed, err)
	}
}

func TestWorkerProcessAcquireAndUploadErrors(t *testing.T) {
	t.Run("acquire_error", func(t *testing.T) {
		_, client := tests.NewMiniRedisClient(t)
		q := queue.NewQueue(client, 10)
		s := store.NewRedisStore(client)
		stats := queue.NewStats(client)
		pm := &fakePool{acquireErr: context.DeadlineExceeded}

		w := NewWorker(1, q, s, stats, pm)
		job := tests.NewJob("job-acquire-err", "python", "pending")
		_ = s.Add(context.Background(), job)

		w.Process(job)

		got, _ := s.Get(context.Background(), job.ID)
		if got.Status != "internal_error" {
			t.Fatalf("expected internal_error, got %s", got.Status)
		}
	})

	t.Run("upload_error_still_releases", func(t *testing.T) {
		_, client := tests.NewMiniRedisClient(t)
		q := queue.NewQueue(client, 10)
		s := store.NewRedisStore(client)
		stats := queue.NewStats(client)
		pm := &fakePool{uploadErr: errors.New("tar upload failed")}

		w := NewWorker(1, q, s, stats, pm)
		job := tests.NewJob("job-upload-err", "go", "pending")
		_ = s.Add(context.Background(), job)

		w.Process(job)

		if !pm.releaseCalled {
			t.Fatalf("expected Release to be called on upload failure")
		}
		got, _ := s.Get(context.Background(), job.ID)
		if got.Status != "internal_error" || got.CompletedAt.IsZero() {
			t.Fatalf("expected internal_error with CompletedAt set, got %+v", got)
		}
	})
}

func TestWorkerProcessLanguageDispatch(t *testing.T) {
	cases := []struct {
		lang     string
		wantFile string
	}{
		{lang: "python", wantFile: "main.py"},
		{lang: "c", wantFile: "main.c"},
		{lang: "cpp", wantFile: "main.cpp"},
		{lang: "go", wantFile: "main.go"},
		{lang: "java", wantFile: "Main.java"},
	}

	for _, tc := range cases {
		t.Run(tc.lang, func(t *testing.T) {
			_, client := tests.NewMiniRedisClient(t)
			q := queue.NewQueue(client, 10)
			s := store.NewRedisStore(client)
			stats := queue.NewStats(client)
			pm := &fakePool{
				results: []sandbox.Result{
					{Status: "success"},
					{Stdout: "ok\n", Status: "success"},
				},
			}

			w := NewWorker(1, q, s, stats, pm)
			job := tests.NewJob("job-"+tc.lang, tc.lang, "pending")
			_ = s.Add(context.Background(), job)
			w.Process(job)

			if pm.uploadedFile != tc.wantFile {
				t.Fatalf("expected uploaded file %s, got %s", tc.wantFile, pm.uploadedFile)
			}
			got, _ := s.Get(context.Background(), job.ID)
			if got.Status != "completed" {
				t.Fatalf("expected completed, got %s", got.Status)
			}
		})
	}
}
