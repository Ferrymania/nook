package service

import (
	"testing"
	"time"

	"go.uber.org/zap"

	"github.com/Ferrymania/nook/internal/model"
	"github.com/Ferrymania/nook/internal/repository"
)

func TestQueueVersionsFollowCommittedWrites(t *testing.T) {
	db := newServiceTestDB(t, &model.ScrapeTask{}, &model.StrmDownloadTask{}, &model.StrmUploadTask{}, &model.MediaSegmentTask{})
	r := repository.New(db)
	ctx := t.Context()
	b := serviceContainerBuilder{c: &Container{}, repos: r, log: zap.NewNop()}
	b.startRealtimeServices()
	hub := b.c.WSHub
	t.Cleanup(hub.Stop)
	sub := hub.Subscribe("ui", []string{QueueVersionsTopic})
	scraper := &ScraperService{repo: r}
	strm := &StrmService{repo: r}
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	versions := func(want [4]uint64) {
		t.Helper()
		s, err := scraper.ScrapeQueueSnapshot(ctx, "", "", 1, 50)
		check(err)
		d, err := strm.DownloadQueueSnapshot(ctx, "", "", 1, 50)
		check(err)
		u, err := strm.UploadQueueSnapshot(ctx, "", "", 1, 50)
		check(err)
		m, err := r.SegmentTask.List(ctx, "", "", 1, 50)
		check(err)
		if got := [4]uint64{s.Version, d.Version, u.Version, m.Version}; got != want {
			t.Fatalf("queue versions = %v, want %v", got, want)
		}
	}

	// Idle worker claims and list-side recovery must never trigger another read.
	_, err := r.ScrapeTask.ClaimPending(ctx, 1)
	check(err)
	_, _, err = r.StrmDownload.ClaimPendingDownload(ctx, 1)
	check(err)
	check(r.SegmentTask.InterruptStale(ctx, time.Now()))
	versions([4]uint64{})

	check(r.ScrapeTask.CreateBatch(ctx, []model.ScrapeTask{{MediaID: "one"}, {MediaID: "two"}}))
	d := &model.StrmDownloadTask{Status: model.StrmTaskPending}
	u := &model.StrmUploadTask{Status: model.StrmTaskPending}
	check(r.StrmDownload.CreateInBatches(ctx, []*model.StrmDownloadTask{d}, 10))
	check(r.StrmUpload.CreateInBatches(ctx, []*model.StrmUploadTask{u}, 10))
	m := &model.MediaSegmentTask{Status: model.SegmentTaskRunning}
	check(r.SegmentTask.Create(ctx, m))
	versions([4]uint64{1, 1, 1, 1})
	select {
	case <-sub.Out:
	case <-time.After(3 * time.Second):
		t.Fatal("missing queue change notification")
	}

	tasks, err := r.ScrapeTask.ClaimPending(ctx, 2)
	check(err)
	_, _, err = r.StrmDownload.ClaimPendingDownload(ctx, 1)
	check(err)
	_, _, err = r.StrmUpload.ClaimPendingUpload(ctx, 1)
	check(err)
	m.Status = model.SegmentTaskFailed
	check(r.SegmentTask.Finish(ctx, m))
	versions([4]uint64{2, 2, 2, 2})

	tasks[0].Status = model.ScrapeTaskFailed
	check(r.ScrapeTask.Update(ctx, &tasks[0]))
	_, err = r.StrmDownload.UpdateIfRunning(ctx, d.ID, map[string]any{"status": model.StrmTaskDone})
	check(err)
	_, err = r.StrmUpload.CancelBatch(ctx, []string{u.ID})
	check(err)
	// A canceled task cannot be completed by a late worker.
	_, err = r.StrmUpload.UpdateIfRunning(ctx, u.ID, map[string]any{"status": model.StrmTaskDone})
	check(err)
	_, err = r.SegmentTask.DeleteFinished(ctx, m.ID)
	check(err)
	versions([4]uint64{3, 3, 3, 3})
	_, err = r.ScrapeTask.RetryAllFailed(ctx)
	check(err)
	_, err = r.StrmDownload.ClearFinished(ctx)
	check(err)
	_, err = r.StrmUpload.RetryBatch(ctx, []string{u.ID})
	check(err)
	if err := r.SegmentTask.Finish(ctx, m); err == nil {
		t.Fatal("finished a deleted task")
	}
	versions([4]uint64{4, 4, 4, 3})
}
