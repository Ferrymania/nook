package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Ferrymania/nook/internal/config"
	"github.com/Ferrymania/nook/internal/model"
)

func manualQueueEnv(t *testing.T, n int) (*ScraperService, []string, ManualScrapeRequest) {
	t.Helper()
	s, _ := newLibraryScrapeEnv(t)
	cfg := &config.Config{}
	cfg.Secrets.TMDbAPIKey = "queue-test-key"
	s.tmdb = NewTMDbProvider(cfg, s.log, nil)
	s.tmdb.client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		var id int
		if _, err := fmt.Sscanf(r.URL.Path, "/3/tv/%d", &id); err != nil {
			return nil, fmt.Errorf("unexpected API path %s", r.URL.Path)
		}
		body := fmt.Sprintf(`{"id":%d,"name":"无限挑战","overview":"来自刮削源","first_air_date":"2005-04-23"}`, id)
		if strings.Contains(r.URL.Path, "/episode/") {
			body = `{"name":"单集标题","runtime":52}`
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	lib := model.Library{Name: "综艺", Path: t.TempDir(), Type: "variety", Enabled: true, ScrapeSettings: &model.LibraryScrapeSettings{}}
	if err := s.repo.Library.Create(t.Context(), &lib); err != nil {
		t.Fatal(err)
	}
	media := make([]model.Media, n)
	for i := range media {
		media[i] = model.Media{LibraryID: lib.ID, Title: "旧标题", Path: filepath.Join(lib.Path, fmt.Sprintf("Test.S03E%03d.strm", i+1)), ScrapeStatus: "no_match"}
	}
	if err := s.repo.DB.CreateInBatches(media, 50).Error; err != nil {
		t.Fatal(err)
	}
	ids := make([]string, n)
	for i := range media {
		ids[i] = media[i].ID
	}
	images := false
	return s, ids, ManualScrapeRequest{Source: "tmdb", Title: "无限挑战", TMDbID: 5092, Year: 2005, MediaType: "tv", Overview: "仅供任务使用", EpisodeImages: &images}
}

func TestManualQueueLargeBatchDedupAndCancel(t *testing.T) {
	s, ids, req := manualQueueEnv(t, 563)
	ctx := t.Context()
	done := make(chan error, 2)
	for range 2 {
		go func() { _, err := s.EnqueueManualMatch(ctx, ids, req); done <- err }()
	}
	a, b := <-done, <-done
	if !((a == nil && errors.Is(b, ErrScrapeActive)) || (b == nil && errors.Is(a, ErrScrapeActive))) {
		t.Fatalf("duplicate submissions: %v %v", a, b)
	}
	select {
	case <-s.queueWake:
	default:
		t.Fatal("queue not woken")
	}
	snap, err := s.ScrapeQueueSnapshot(ctx, "", "", 1, 50)
	if err != nil || snap.Total != 563 || len(snap.ManualBatches) != 1 || snap.ManualBatches[0].Total != 563 || len(snap.Tasks) != 50 {
		t.Fatalf("snapshot: %v, %v", snap, err)
	}
	body, _ := json.Marshal(snap)
	if strings.Contains(string(body), req.Overview) {
		t.Fatal("private candidate included in queue payload")
	}
	batch := snap.ManualBatches[0].BatchID
	claimed, err := s.repo.ScrapeTask.ClaimPending(ctx, 4)
	if err != nil || len(claimed) != 4 || claimed[0].EpisodeImages {
		t.Fatalf("claim: %v %v", claimed, err)
	}
	if n, err := s.ManualBatchAction(ctx, batch, "cancel"); err != nil || n != 563 {
		t.Fatalf("cancel: %v, %v", n, err)
	}
	s.processScrapeTask(ctx, &claimed[0])
	row, _ := s.repo.Media.FindByID(ctx, claimed[0].MediaID)
	counts, _ := s.repo.ScrapeTask.CountByStatus(ctx)
	if row.TMDbID != 0 || counts[model.ScrapeTaskCanceled] != 563 {
		t.Fatalf("processed an already canceled episode: %v, %d", counts, row.TMDbID)
	}
}

func TestManualQueueRestartAndRetryUsesSelection(t *testing.T) {
	s, ids, req := manualQueueEnv(t, 3)
	ctx := t.Context()
	batch, err := s.EnqueueManualMatch(ctx, ids[:2], req)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.repo.ScrapeTask.ClaimPending(ctx, 1); err != nil {
		t.Fatal(err)
	}
	s = NewScraperService(s.cfg, s.log, s.repo, s.tmdb, nil, nil, nil, s.hub)
	if n, err := s.repo.ScrapeTask.ResetRunningToPending(ctx); err != nil || n != 1 {
		t.Fatalf("reset: %d %v", n, err)
	}
	if err := s.repo.DB.Where("id = ?", ids[0]).Delete(&model.Media{}).Error; err != nil {
		t.Fatal(err)
	}
	tasks, err := s.repo.ScrapeTask.ClaimPending(ctx, 4)
	if err != nil || len(tasks) != 2 {
		t.Fatalf("claim: %v", err)
	}
	for i := range tasks {
		s.processScrapeTask(ctx, &tasks[i])
	}
	snap, err := s.ScrapeQueueSnapshot(ctx, "failed", "", 1, 1)
	if err != nil || len(snap.ManualBatches) != 1 || snap.ManualBatches[0].Done != 1 || snap.ManualBatches[0].Failed != 1 {
		t.Fatalf("expected one success and one failure: %+v %v", snap, err)
	}
	if err := s.repo.DB.Unscoped().Model(&model.Media{}).Where("id = ?", ids[0]).Update("deleted_at", nil).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := s.EnqueueManualMatch(ctx, ids[2:], req); err != nil {
		t.Fatal(err)
	}
	if n, err := s.ManualBatchAction(ctx, batch, "retry"); err != nil || n != 1 {
		t.Fatalf("retry: %d, %v", n, err)
	}
	tasks, err = s.repo.ScrapeTask.ClaimPending(ctx, 4)
	if err != nil || len(tasks) != 2 {
		t.Fatalf("claim after retry: %v %v", tasks, err)
	}
	for i := range tasks {
		s.processScrapeTask(ctx, &tasks[i])
	}
	for i, id := range ids {
		row, err := s.repo.Media.FindByID(ctx, id)
		if err != nil || row.TMDbID != 5092 || row.Title != req.Title || row.SeasonNum != 3 || row.EpisodeNum != i+1 || row.ScrapeStatus != "matched" {
			t.Fatalf("episode %d: %+v %v", i+1, row, err)
		}
	}
}

func TestManualQueueCancelRunning(t *testing.T) {
	s, ids, req := manualQueueEnv(t, 2)
	ctx := t.Context()
	if _, err := s.EnqueueManualMatch(ctx, ids, req); err != nil {
		t.Fatal(err)
	}
	tasks, err := s.repo.ScrapeTask.ClaimPending(ctx, 1)
	if err != nil || len(tasks) != 1 {
		t.Fatal(err)
	}
	task := &tasks[0]
	s.nextScrapeAt = time.Now().Add(time.Minute)
	done := make(chan struct{})
	go func() { defer close(done); s.processScrapeTask(ctx, task) }()
	waitForCondition(t, time.Second, func() bool {
		s.queueMu.Lock()
		defer s.queueMu.Unlock()
		return s.manualRunning[task.ID] != nil
	})
	if err := s.CancelScrapeTask(ctx, task.ID); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("worker did not cancel")
	}
	row, _ := s.repo.ScrapeTask.FindByID(ctx, task.ID)
	if row.Status != model.ScrapeTaskCanceled {
		t.Fatalf("late worker overwrote cancel: %s", row.Status)
	}
	if err := s.RetryScrapeTask(ctx, row.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.EnqueueManualMatch(ctx, ids, req); !errors.Is(err, ErrScrapeActive) {
		t.Fatalf("duplicate retry: %v", err)
	}
}

func TestManualQueueContinuesAfterRequestEnds(t *testing.T) {
	s, ids, req := manualQueueEnv(t, 563)
	var lookups, episodes atomic.Int32
	transport := s.tmdb.client.Transport
	s.tmdb.client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/3/tv/5092" {
			lookups.Add(1)
		} else if strings.Contains(r.URL.Path, "/episode/") {
			episodes.Add(1)
		}
		return transport.RoundTrip(r)
	})
	request, closeWindow := context.WithCancel(t.Context())
	defer closeWindow()
	batch, err := s.EnqueueManualMatch(request, ids, req)
	if err != nil {
		t.Fatal(err)
	}
	closeWindow()

	worker, stop := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); s.queueWorker(worker) }()
	defer func() { stop(); <-done }()
	waitForCondition(t, 45*time.Second, func() bool {
		counts, err := s.repo.ScrapeTask.CountByStatus(t.Context())
		if err != nil || counts[model.ScrapeTaskFailed] != 0 {
			t.Fatalf("batch %s: %v, %v", batch, counts, err)
		}
		return counts[model.ScrapeTaskDone] == int64(len(ids))
	})
	if lookups.Load() != 1 || episodes.Load() != int32(len(ids)) {
		t.Fatalf("series lookups=%d episode lookups=%d", lookups.Load(), episodes.Load())
	}
	var compact int64
	if err := s.repo.DB.Model(&model.ScrapeTask{}).Where("manual_batch_id = ? AND manual_match_id = ? AND matched_title = '' AND matched_year = 0 AND poster_url = '' AND backdrop_url = ''", batch, req.TMDbID).Count(&compact).Error; err != nil || compact != int64(len(ids)) {
		t.Fatalf("compact tasks=%d err=%v", compact, err)
	}
	var matched int64
	if err := s.repo.DB.Model(&model.Media{}).Where("tm_db_id = ? AND title = ?", req.TMDbID, req.Title).Count(&matched).Error; err != nil || matched != int64(len(ids)) {
		t.Fatalf("matched %d of %d, err=%v", matched, len(ids), err)
	}
}

func TestManualQueueRetryDoesNotOverrideNewSelection(t *testing.T) {
	s, ids, req := manualQueueEnv(t, 2)
	ctx := t.Context()
	batch, err := s.EnqueueManualMatch(ctx, ids, req)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.repo.DB.Model(&model.ScrapeTask{}).Where("manual_batch_id = ?", batch).Update("status", model.ScrapeTaskFailed).Error; err != nil {
		t.Fatal(err)
	}
	req.TMDbID = 123
	if _, err := s.EnqueueManualMatch(ctx, ids, req); err != nil {
		t.Fatal(err)
	}
	if n, err := s.ManualBatchAction(ctx, batch, "retry"); err != nil || n != 0 {
		t.Fatalf("retried while a newer manual match was active: %d, %v", n, err)
	}
	tasks, err := s.repo.ScrapeTask.ClaimPending(ctx, 4)
	if err != nil || len(tasks) != 2 {
		t.Fatalf("claimed %d, %v", len(tasks), err)
	}
	for i := range tasks {
		s.processScrapeTask(ctx, &tasks[i])
	}
	if n, err := s.RetryAllFailedScrapeTasks(ctx); err != nil || n != 0 {
		t.Fatalf("retried obsolete selection: %d, %v", n, err)
	}
}

func TestManualQueueProviderFailureAndRetry(t *testing.T) {
	s, ids, req := manualQueueEnv(t, 1)
	ctx := t.Context()
	batch, err := s.EnqueueManualMatch(ctx, ids, req)
	if err != nil {
		t.Fatal(err)
	}
	transport := s.tmdb.client.Transport
	var paths []string
	s.tmdb.client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		paths = append(paths, r.URL.Path)
		return &http.Response{StatusCode: 503, Body: http.NoBody}, nil
	})
	run := func() model.ScrapeTask {
		t.Helper()
		tasks, err := s.repo.ScrapeTask.ClaimPending(ctx, 1)
		if err != nil || len(tasks) != 1 {
			t.Fatalf("claim: %v %v", tasks, err)
		}
		s.processScrapeTask(ctx, &tasks[0])
		return tasks[0]
	}
	task := run()
	if task.Status != model.ScrapeTaskFailed || strings.Contains(task.Error, "queue-test-key") || strings.Join(paths, ",") != "/3/tv/5092" {
		t.Fatalf("unexpected failure: %s %s %v", task.Status, task.Error, paths)
	}
	row, err := s.repo.Media.FindByID(ctx, ids[0])
	if err != nil || row.Title != "旧标题" || row.TMDbID != 0 {
		t.Fatalf("failed lookup changed media: %v %v", row, err)
	}
	s.tmdb.client.Transport = transport
	if n, err := s.ManualBatchAction(ctx, batch, "retry"); err != nil || n != 1 {
		t.Fatalf("retry: %d %v", n, err)
	}
	if task := run(); task.Status != model.ScrapeTaskDone {
		t.Fatalf("retry failed: %s", task.Error)
	}
}

func TestManualQueueProviderIDs(t *testing.T) {
	s, ids, _ := manualQueueEnv(t, 3)
	s.cfg.Secrets.TheTVDBAPIKey = "test"
	s.bangumi.apiConfig, s.thetvdb.apiConfig = nil, nil
	mock := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		body, ok := map[string]string{
			"/3/movie/42":            `{"id":42,"title":"电影"}`,
			"/v0/subjects/42":        `{"id":42,"name_cn":"动画"}`,
			"/v4/login":              `{"data":{"token":"test"}}`,
			"/v4/series/42/extended": `{"data":{"id":42,"name":"剧集"}}`,
		}[r.URL.Path]
		if !ok {
			return nil, fmt.Errorf("unexpected path: %s", r.URL.Path)
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	s.tmdb.client.Transport = mock
	s.bangumi.client.Transport = mock
	s.thetvdb.client.Transport = mock
	for i, tc := range []struct {
		req   ManualScrapeRequest
		title string
	}{
		{ManualScrapeRequest{Source: "tmdb", MediaType: "movie", TMDbID: 42}, "电影"},
		{ManualScrapeRequest{Source: "bangumi", BangumiID: 42}, "动画"},
		{ManualScrapeRequest{Source: "thetvdb", TheTVDBID: "series-42"}, "剧集"},
	} {
		ctx := t.Context()
		if _, err := s.EnqueueManualMatch(ctx, ids[i:i+1], tc.req); err != nil {
			t.Fatal(err)
		}
		tasks, err := s.repo.ScrapeTask.ClaimPending(ctx, 1)
		if err != nil || len(tasks) != 1 || tasks[0].ManualMatchID != 42 {
			t.Fatalf("claim: %v %v", tasks, err)
		}
		match, err := s.queuedManualMatch(ctx, &tasks[0])
		if err != nil || match.Title != tc.title {
			t.Fatalf("%s: got %v, %v", tc.req.Source, match, err)
		}
	}
}
