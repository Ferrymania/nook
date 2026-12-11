package service

import (
	"context"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Ferrymania/nook/internal/model"
	"go.uber.org/zap"
)

func TestStrmQueueIdleChecksAndWake(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		svc := NewStrmService(nil, zap.NewNop(), nil, nil)
		defer svc.Stop()
		const workers = 6
		var checks atomic.Int32
		pending := make(chan int, workers)
		claim := func(context.Context, int) ([]int, *time.Time, error) {
			checks.Add(1)
			select {
			case task := <-pending:
				return []int{task}, nil, nil
			default:
				return nil, nil, nil
			}
		}
		received := make(chan int, workers)
		for range workers {
			go func() {
				batch := nextStrmBatch(t.Context(), svc, &svc.downloadQueue, 1, claim)
				if len(batch) > 0 {
					received <- batch[0]
				}
			}()
		}
		synctest.Wait()
		time.Sleep(59 * time.Second)
		synctest.Wait()
		if got := checks.Load(); got != 1 {
			t.Fatalf("idle checks before first fallback = %d, want 1", got)
		}
		time.Sleep(time.Second)
		synctest.Wait()
		if got := checks.Load(); got != 2 {
			t.Fatalf("idle checks after fallback = %d, want 2", got)
		}
		for task := range workers {
			pending <- task
		}
		svc.downloadQueue.notify()
		synctest.Wait()
		if len(received) != workers || len(pending) != 0 {
			t.Fatalf("one notification woke %d workers, %d tasks still pending", len(received), len(pending))
		}
	})
}

func TestStrmQueueWakeDuringClaimAndRetryDeadline(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		svc := NewStrmService(nil, zap.NewNop(), nil, nil)
		defer svc.Stop()
		due := time.Now().Add(30 * time.Second)
		var checks atomic.Int32
		claim := func(context.Context, int) ([]int, *time.Time, error) {
			if checks.Add(1) == 1 {
				// A retry was queued after the empty query but before the worker waited.
				svc.uploadQueue.notify()
				return nil, nil, nil
			}
			if time.Now().Before(due) {
				return nil, &due, nil
			}
			return []int{1}, nil, nil
		}
		received := make(chan []int, 1)
		go func() { received <- nextStrmBatch(t.Context(), svc, &svc.uploadQueue, 1, claim) }()
		synctest.Wait()
		time.Sleep(29 * time.Second)
		synctest.Wait()
		if got := checks.Load(); got != 2 || len(received) != 0 {
			t.Fatalf("before retry: %d checks, %d batches", got, len(received))
		}
		time.Sleep(time.Second)
		synctest.Wait()
		if got := checks.Load(); got != 3 || len(received) != 1 {
			t.Fatalf("at retry deadline: %d checks, %d batches", got, len(received))
		}
	})
}

func TestStrmQueuesRecoverPersistedTasks(t *testing.T) {
	t.Parallel()
	svc := testStrmService(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	defer svc.Stop()
	due := time.Now().Add(time.Hour).Truncate(time.Microsecond)
	runningDownload := &model.StrmDownloadTask{Status: model.StrmTaskRunning}
	runningUpload := &model.StrmUploadTask{Status: model.StrmTaskRunning}
	st := strmSyncState{s: svc, ctx: ctx,
		pendingDownloads: []*model.StrmDownloadTask{runningDownload, {Status: model.StrmTaskPending, NextTryAt: &due}},
		pendingUploads:   []*model.StrmUploadTask{runningUpload, {Status: model.StrmTaskPending, NextTryAt: &due}},
	}
	st.flushPendingDownloads()
	st.flushPendingUploads()
	if len(svc.downloadQueue.wake) != 1 || len(svc.uploadQueue.wake) != 1 {
		t.Fatal("committed batches must notify both queues")
	}

	// A fresh process has the same database and no in-memory notifications.
	restarted := NewStrmService(nil, zap.NewNop(), svc.repo, svc.crypto)
	defer restarted.Stop()
	restarted.Start(ctx)
	for deadline := time.Now().Add(5 * time.Second); ; {
		d, err := svc.repo.StrmDownload.FindByID(ctx, runningDownload.ID)
		if err != nil {
			t.Fatal(err)
		}
		u, err := svc.repo.StrmUpload.FindByID(ctx, runningUpload.ID)
		if err != nil {
			t.Fatal(err)
		}
		// The fixture has no cloud account, so these tasks finish locally.
		if d.FinishedAt != nil && u.FinishedAt != nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("interrupted tasks did not run on startup: download %s, upload %s", d.Status, u.Status)
		}
		time.Sleep(10 * time.Millisecond)
	}
	downloads, nextDownload, err := svc.repo.StrmDownload.ClaimPendingDownload(ctx, 1)
	if err != nil || len(downloads) != 0 || nextDownload == nil || !nextDownload.Equal(due) {
		t.Fatalf("download retry after restart: %v, %v, %v", downloads, nextDownload, err)
	}
	uploads, nextUpload, err := svc.repo.StrmUpload.ClaimPendingUpload(ctx, 1)
	if err != nil || len(uploads) != 0 || nextUpload == nil || !nextUpload.Equal(due) {
		t.Fatalf("upload retry after restart: %v, %v, %v", uploads, nextUpload, err)
	}
}
