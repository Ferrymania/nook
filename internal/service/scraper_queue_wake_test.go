package service

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Ferrymania/nook/internal/model"
)

func TestScrapeQueueIdleAndWake(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		s := NewScraperService(nil, nil, nil, nil, nil, nil, nil, nil)
		var checks atomic.Int32
		var ready atomic.Bool
		claim := func(_ context.Context, limit int) ([]model.ScrapeTask, error) {
			checks.Add(1)
			if limit != 4 {
				t.Errorf("claim limit = %d, want 4", limit)
			}
			if ready.Load() {
				return []model.ScrapeTask{{MediaID: "new"}}, nil
			}
			return nil, nil
		}
		result := make(chan []model.ScrapeTask, 1)
		go func() { result <- s.nextScrapeBatch(t.Context(), claim) }()
		synctest.Wait()
		time.Sleep(59 * time.Second)
		synctest.Wait()
		if got := checks.Load(); got != 1 {
			t.Fatalf("idle claims before first fallback = %d, want 1 startup claim", got)
		}
		time.Sleep(time.Second)
		synctest.Wait()
		if got := checks.Load(); got != 2 {
			t.Fatalf("claims after one minute = %d, want 2", got)
		}
		ready.Store(true)
		s.notifyScrapeQueue()
		synctest.Wait()
		if got := checks.Load(); got != 3 || len(result) != 1 {
			t.Fatalf("worker did not wake immediately: %d claims, %d batches", got, len(result))
		}
	})
}

func TestScrapeQueueWakeDuringClaimAndBackoff(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		s := NewScraperService(nil, nil, nil, nil, nil, nil, nil, nil)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		var checks atomic.Int32
		claim := func(context.Context, int) ([]model.ScrapeTask, error) {
			switch checks.Add(1) {
			case 1:
				// Inserts commit between the empty SELECT and the worker waiting.
				for range 10 {
					s.notifyScrapeQueue()
				}
			case 2:
				return nil, errors.New("temporary database failure")
			}
			return nil, nil
		}
		done := make(chan struct{})
		go func() {
			defer close(done)
			s.nextScrapeBatch(ctx, claim)
		}()
		synctest.Wait()
		s.notifyScrapeQueue()
		time.Sleep(2 * time.Second)
		synctest.Wait()
		if got := checks.Load(); got != 2 {
			t.Fatalf("missed wake or bypassed error backoff: %d claims", got)
		}
		time.Sleep(time.Second)
		synctest.Wait()
		if got := checks.Load(); got != 3 {
			t.Fatalf("claims after retry = %d, want 3", got)
		}
		cancel()
		synctest.Wait()
		select {
		case <-done:
		default:
			t.Fatal("idle worker did not stop on cancellation")
		}
	})
}

func TestScrapeQueueEnqueueAndRetrySignals(t *testing.T) {
	t.Parallel()
	s, _ := newLibraryScrapeEnv(t)
	ctx := t.Context()
	lib := model.Library{Name: "Movies", Type: "movie", Path: t.TempDir(), Enabled: true}
	if err := s.repo.Library.Create(ctx, &lib); err != nil {
		t.Fatal(err)
	}
	rows := []model.Media{
		{LibraryID: lib.ID, Path: "one.mkv", Title: "One", ScrapeStatus: "pending"},
		{LibraryID: lib.ID, Path: "two.mkv", Title: "Two", ScrapeStatus: "pending"},
	}
	if err := s.repo.DB.Create(&rows).Error; err != nil {
		t.Fatal(err)
	}
	expectSignal := func(want bool) {
		t.Helper()
		select {
		case <-s.queueWake:
			if !want {
				t.Fatal("unexpected wake without new work")
			}
		default:
			if want {
				t.Fatal("missing wake after commit")
			}
		}
	}

	task, err := s.EnqueueMedia(ctx, rows[0].ID, ScrapeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	expectSignal(true)
	if _, err := s.EnqueueMedia(ctx, rows[0].ID, ScrapeOptions{}); err != nil {
		t.Fatal(err)
	}
	expectSignal(false)
	if n, err := s.EnqueueAll(ctx, ScrapeOptions{}); err != nil || n != 1 {
		t.Fatalf("enqueue all = %d, %v", n, err)
	}
	expectSignal(true)
	if n, err := s.EnqueueLibrary(ctx, lib.ID, ScrapeOptions{}); err != nil || n != 0 {
		t.Fatalf("duplicate library enqueue = %d, %v", n, err)
	}
	expectSignal(false)

	if err := s.CancelScrapeTask(ctx, task.ID); err != nil {
		t.Fatal(err)
	}
	expectSignal(false)
	if err := s.RetryScrapeTask(ctx, task.ID); err != nil {
		t.Fatal(err)
	}
	expectSignal(true)
	retry := func(want int64) {
		t.Helper()
		if n, err := s.BatchActionScrapeTasks(ctx, "retry", []string{task.ID}); err != nil || n != want {
			t.Fatalf("batch retry = %d, %v, want %d", n, err, want)
		}
		expectSignal(want > 0)
	}
	retry(0)
	if err := s.CancelScrapeTask(ctx, task.ID); err != nil {
		t.Fatal(err)
	}
	retry(1)
	task.Status = model.ScrapeTaskFailed
	if err := s.repo.ScrapeTask.Update(ctx, task); err != nil {
		t.Fatal(err)
	}
	if n, err := s.RetryAllFailedScrapeTasks(ctx); err != nil || n != 1 {
		t.Fatalf("retry all = %d, %v", n, err)
	}
	expectSignal(true)
}

func TestScrapeQueueDrainsOnRestart(t *testing.T) {
	t.Parallel()
	s, _ := newLibraryScrapeEnv(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	// Leave more than one batch on disk with no wake signal. Missing media
	// lets every task reach a terminal state without contacting any provider.
	tasks := make([]model.ScrapeTask, 5)
	for i := range tasks {
		tasks[i].Status = model.ScrapeTaskPending
		tasks[i].MediaID = "missing"
	}
	tasks[0].Status = model.ScrapeTaskRunning
	if err := s.repo.ScrapeTask.CreateBatch(ctx, tasks); err != nil {
		t.Fatal(err)
	}
	s.Start(ctx)
	drained := func() bool {
		counts, err := s.repo.ScrapeTask.CountByStatus(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return counts[model.ScrapeTaskFailed] == int64(len(tasks))
	}
	waitForCondition(t, 5*time.Second, drained)
	if n, err := s.RetryAllFailedScrapeTasks(ctx); err != nil || n != int64(len(tasks)) {
		t.Fatalf("retry after restart = %d, %v", n, err)
	}
	waitForCondition(t, 5*time.Second, drained)
}
