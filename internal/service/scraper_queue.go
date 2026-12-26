package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"go.uber.org/zap"

	"github.com/Ferrymania/nook/internal/helper"
	"github.com/Ferrymania/nook/internal/model"
	"github.com/Ferrymania/nook/internal/repository"
)

type ScrapeQueueCounts struct {
	Pending  int64 `json:"pending"`
	Running  int64 `json:"running"`
	Done     int64 `json:"done"`
	Failed   int64 `json:"failed"`
	Canceled int64 `json:"canceled"`
}

type ScrapeQueueSnapshot struct {
	ManualBatches []ManualBatchProgress `json:"manual_batches,omitempty"`
	Version       uint64                `json:"version"`
	Counts        ScrapeQueueCounts     `json:"counts"`
	Tasks         []model.ScrapeTask    `json:"tasks"`
	Total         int64                 `json:"total"`
	Page          int                   `json:"page"`
	PageSize      int                   `json:"page_size"`
}

// Start 启动刮削任务队列的后台消费者。
func (s *ScraperService) Start(ctx context.Context) {
	if s == nil {
		return
	}
	// 启动自愈：进程中断遗留的 running 任务重置为 pending，否则永久卡死
	// （ClaimPending 只认 pending，重试按钮也拒绝 running）。
	if n, err := s.repo.ScrapeTask.ResetRunningToPending(ctx); err == nil && n > 0 && s.log != nil {
		s.log.Warn("scrape tasks reset from running to pending after restart", zap.Int64("count", n))
	} else if err != nil && s.log != nil {
		s.log.Warn("reset running scrape tasks failed", zap.Error(err))
	}
	go s.queueWorker(ctx)
}

// 入队提交后通知。队列内容保存在数据库，一次唤醒就能处理多批任务。
func (s *ScraperService) notifyScrapeQueue() {
	select {
	case s.queueWake <- struct{}{}:
	default:
	}
}

func (s *ScraperService) notifyScrapeRetries(count int64, err error) (int64, error) {
	if err == nil && count > 0 {
		s.notifyScrapeQueue()
	}
	return count, err
}

func (s *ScraperService) nextScrapeBatch(ctx context.Context, claim func(context.Context, int) ([]model.ScrapeTask, error)) []model.ScrapeTask {
	const claimBatch = 4
	for ctx.Err() == nil {
		// 只在查询前合并已有通知，查询期间入队的通知要保留到下方等待时。
		select {
		case <-s.queueWake:
		default:
		}

		tasks, err := claim(ctx, claimBatch)
		if err != nil {
			if s.log != nil && ctx.Err() == nil {
				s.log.Warn("claim pending scrape task failed", zap.Error(err))
			}
			sleepContext(ctx, 3*time.Second)
			continue
		}
		if len(tasks) > 0 {
			return tasks
		}
		select {
		case <-ctx.Done():
			return nil
		case <-s.queueWake:
		case <-time.After(time.Minute): // 兜底检查其他进程写入或遗漏的任务。
		}
	}
	return nil
}

func (s *ScraperService) queueWorker(ctx context.Context) {
	sem := make(chan struct{}, 2) // 最大并发刮削数：2

	for {
		tasks := s.nextScrapeBatch(ctx, s.repo.ScrapeTask.ClaimPending)
		if len(tasks) == 0 {
			return
		}
		var wg sync.WaitGroup
		for i := range tasks {
			wg.Add(1)
			go func(t *model.ScrapeTask) {
				defer wg.Done()
				select {
				case <-ctx.Done():
					// 任务已被 Claim 置为 running：停机前回写 pending，
					// 避免留下永久卡死的任务。
					s.requeueClaimedScrapeTask(t)
					return
				case sem <- struct{}{}:
				}
				defer func() { <-sem }()

				// 刮削要解析远端元数据响应，单个任务 panic 不应拖垮队列 worker。
				helper.Run(s.log, "scraper.task", func() {
					s.processScrapeTask(ctx, t)
				})
			}(&tasks[i])
		}
		wg.Wait()
	}
}

// requeueClaimedScrapeTask 把已认领但未开始执行的任务回写为 pending。
func (s *ScraperService) requeueClaimedScrapeTask(t *model.ScrapeTask) {
	t.Status = model.ScrapeTaskPending
	t.StartedAt = nil
	if _, err := s.repo.ScrapeTask.UpdateIfRunning(context.Background(), t); err != nil && s.log != nil {
		s.log.Warn("requeue claimed scrape task failed", zap.Error(err), zap.String("id", t.ID))
	}
}

func (s *ScraperService) processScrapeTask(ctx context.Context, task *model.ScrapeTask) {
	epArtwork := task.EpisodeImages
	usedProvider := ""
	failureReason := ""
	options := ScrapeOptions{
		EpisodeArtwork: &epArtwork,
		IncludeMatched: task.RefreshMatched,
		Mode:           task.Mode,
		RetryNoMatch:   true,
		resultFailure:  &failureReason,
	}

	var enrichErr error
	var refreshed *model.Media
	if task.ManualBatchID != "" {
		refreshed, enrichErr = s.runManualTask(ctx, task, options)
	} else {
		options.resultProvider = &usedProvider
		media, err := s.repo.Media.FindByID(ctx, task.MediaID)
		if err != nil || media == nil {
			enrichErr = errors.New("媒体项已不存在或被删除")
		} else {
			enrichErr = s.EnrichOneWithOptions(ctx, media, options)
			refreshed, _ = s.repo.Media.FindByID(ctx, media.ID)
		}
	}
	if ctx.Err() != nil {
		s.requeueClaimedScrapeTask(task)
		return
	}
	now := time.Now()
	task.FinishedAt = &now

	if enrichErr == nil && refreshed != nil && refreshed.ScrapeStatus == "matched" {
		task.Status = model.ScrapeTaskDone
		task.Error = ""
		if task.ManualBatchID == "" {
			task.MatchedTitle = refreshed.Title
			task.MatchedYear = refreshed.Year
			task.PosterURL = refreshed.PosterURL
			task.BackdropURL = refreshed.BackdropURL
			task.Provider = strings.ToLower(strings.TrimSpace(usedProvider))
		}
		if task.Provider == "" {
			task.Provider = "unknown"
		}
	} else {
		task.Status = model.ScrapeTaskFailed
		if enrichErr != nil {
			task.Error = enrichErr.Error()
		} else if refreshed != nil && refreshed.ScrapeStatus == "no_match" {
			task.Error = firstText(failureReason, "未搜索到匹配的元数据")
		} else {
			task.Error = "刮削未完成匹配"
		}
	}

	updated, err := s.repo.ScrapeTask.UpdateIfRunning(ctx, task)
	if err != nil && s.log != nil {
		s.log.Warn("failed to save scrape task result", zap.String("id", task.ID), zap.Error(err))
	}
	if updated && s.hub != nil {
		s.hub.Publish("scraper_queue", map[string]any{
			"task_id": task.ID,
			"status":  task.Status,
			"title":   task.MediaTitle,
		})
	}
}

func (s *ScraperService) mediaKind(m *model.Media, lib *model.Library) string {
	if m == nil {
		return ""
	}
	if lib != nil && lib.Type != "" {
		return lib.Type
	}
	if mediaIsEpisodic(m, lib) {
		return "tv"
	}
	return "movie"
}

// EnqueueMedia 把单个媒体项放入刮削队列。
func (s *ScraperService) EnqueueMedia(ctx context.Context, mediaID string, options ScrapeOptions) (*model.ScrapeTask, error) {
	if s == nil || s.repo == nil {
		return nil, errors.New("scraper service not initialized")
	}
	media, err := s.repo.Media.FindByID(ctx, mediaID)
	if err != nil || media == nil {
		return nil, errors.New("media not found")
	}

	libName := ""
	var lib *model.Library
	if strings.TrimSpace(media.LibraryID) != "" {
		lib, err = s.repo.Library.FindByID(ctx, media.LibraryID)
		if err != nil {
			return nil, err
		}
		if lib != nil {
			libName = lib.Name
		}
	}

	if options.automatic && media.ScrapeStatus != "" && media.ScrapeStatus != "pending" && (media.ScrapeStatus != "matched" || !autoFillMissing(lib)) {
		return nil, nil
	}
	options, err = s.libraryQueueOptions(ctx, lib, options)
	if err != nil {
		return nil, err
	}
	if options.Mode == ScrapeMissing && media.ScrapeStatus == "matched" {
		if !needsMetadataFill(lib, media, options, s.canFillEpisodes(ctx, lib)) {
			return nil, nil
		}
		if options.automatic {
			var count int64
			if err := s.recentFills(ctx, options).Where("media_id = ?", media.ID).Count(&count).Error; err != nil || count > 0 {
				return nil, err
			}
		}
	}
	s.queueMu.Lock()
	defer s.queueMu.Unlock()
	active, err := s.repo.ScrapeTask.FindActiveByMediaID(ctx, mediaID)
	if err != nil {
		return nil, err
	}
	if active != nil {
		return active, nil
	}
	task := &model.ScrapeTask{
		MediaID:        media.ID,
		LibraryID:      media.LibraryID,
		LibraryName:    libName,
		MediaTitle:     media.Title,
		MediaPath:      media.Path,
		MediaType:      s.mediaKind(media, lib),
		Status:         model.ScrapeTaskPending,
		EpisodeImages:  options.episodeArtworkEnabled(),
		RefreshMatched: options.IncludeMatched || options.RefreshWeakMatched,
		Mode:           options.Mode,
	}

	if err := s.repo.ScrapeTask.Create(ctx, task); err != nil {
		return nil, err
	}
	s.notifyScrapeQueue()
	return task, nil
}

// EnqueueLibrary 把指定媒体库内的所有候选媒体批量推入刮削队列。
func (s *ScraperService) EnqueueLibrary(ctx context.Context, libraryID string, options ScrapeOptions) (int, error) {
	if s == nil || s.repo == nil {
		return 0, errors.New("scraper service not initialized")
	}

	lib, err := s.repo.Library.FindByID(ctx, libraryID)
	if err != nil || lib == nil {
		return 0, errors.New("library not found")
	}
	options, err = s.libraryQueueOptions(ctx, lib, options)
	if err != nil {
		return 0, err
	}

	rows, err := s.scrapeCandidateRows(ctx, libraryID, options)
	if err != nil {
		return 0, err
	}
	if len(rows) == 0 {
		return 0, nil
	}

	if options.Mode == ScrapeMissing {
		episodes := s.canFillEpisodes(ctx, lib)
		candidates := rows[:0]
		for i := range rows {
			if rows[i].ScrapeStatus != "matched" || needsMetadataFill(lib, &rows[i], options, episodes) {
				candidates = append(candidates, rows[i])
			}
		}
		rows = candidates
		if len(rows) == 0 {
			return 0, nil
		}
	}

	// 去重：排除已有 pending/running 任务的媒体，防止"先单集入队再点
	// 整库刮削"产生重复任务并被并发双刮（同一 Media 行被并发写两次）。
	mediaIDs := make([]string, 0, len(rows))
	for _, m := range rows {
		mediaIDs = append(mediaIDs, m.ID)
	}
	s.queueMu.Lock()
	defer s.queueMu.Unlock()
	activeByMedia, err := s.repo.ScrapeTask.FindActiveByMediaIDs(ctx, mediaIDs)
	if err != nil {
		return 0, err
	}

	tasks := make([]model.ScrapeTask, 0, len(rows))
	for _, m := range rows {
		if activeByMedia != nil && activeByMedia[m.ID] {
			continue
		}
		tasks = append(tasks, model.ScrapeTask{
			MediaID:        m.ID,
			LibraryID:      lib.ID,
			LibraryName:    lib.Name,
			MediaTitle:     m.Title,
			MediaPath:      m.Path,
			MediaType:      s.mediaKind(&m, lib),
			Status:         model.ScrapeTaskPending,
			EpisodeImages:  options.episodeArtworkEnabled(),
			RefreshMatched: options.IncludeMatched || options.RefreshWeakMatched,
			Mode:           options.Mode,
		})
	}

	if len(tasks) == 0 {
		return 0, nil
	}
	if err := s.repo.ScrapeTask.CreateBatch(ctx, tasks); err != nil {
		return 0, err
	}
	s.notifyScrapeQueue()
	return len(tasks), nil
}

// EnqueueAll 把所有已启用媒体库的媒体推入刮削队列。
func (s *ScraperService) EnqueueAll(ctx context.Context, options ScrapeOptions) (int, error) {
	if s == nil || s.repo == nil {
		return 0, errors.New("scraper service not initialized")
	}
	libs, err := s.repo.Library.List(ctx)
	if err != nil {
		return 0, err
	}
	total := 0
	for _, lib := range libs {
		if !lib.Enabled {
			continue
		}
		n, err := s.EnqueueLibrary(ctx, lib.ID, options)
		if err != nil {
			if s.log != nil {
				s.log.Warn("enqueue library for scrape failed", zap.String("library", lib.ID), zap.Error(err))
			}
			continue
		}
		total += n
	}
	return total, nil
}

func (s *ScraperService) ScrapeQueueSnapshot(ctx context.Context, status, search string, page, pageSize int) (*ScrapeQueueSnapshot, error) {
	page, pageSize = repository.NormalizeQueuePage(page, pageSize)
	version := s.repo.ScrapeTask.Version()
	tasks, total, err := s.repo.ScrapeTask.List(ctx, status, search, page, pageSize)
	if err != nil {
		return nil, err
	}
	countsMap, err := s.repo.ScrapeTask.CountByStatus(ctx)
	if err != nil {
		return nil, err
	}
	snap := &ScrapeQueueSnapshot{
		Version: version,
		Counts: ScrapeQueueCounts{
			Pending:  countsMap[model.ScrapeTaskPending],
			Running:  countsMap[model.ScrapeTaskRunning],
			Done:     countsMap[model.ScrapeTaskDone],
			Failed:   countsMap[model.ScrapeTaskFailed],
			Canceled: countsMap[model.ScrapeTaskCanceled],
		},
		Tasks:    tasks,
		Total:    total,
		Page:     page,
		PageSize: pageSize,
	}
	snap.ManualBatches, err = s.manualBatchProgress(ctx, tasks)
	return snap, err
}

func (s *ScraperService) CancelScrapeTask(ctx context.Context, id string) error {
	n, err := s.BatchActionScrapeTasks(ctx, "cancel", []string{id})
	if err == nil && n == 0 {
		return errors.New("任务已完成或已终止，无法取消")
	}
	return err
}

func (s *ScraperService) RetryScrapeTask(ctx context.Context, id string) error {
	s.queueMu.Lock()
	defer s.queueMu.Unlock()
	task, err := s.repo.ScrapeTask.FindByID(ctx, id)
	if err != nil || task == nil {
		return errors.New("刮削任务不存在")
	}
	if task.Status == model.ScrapeTaskFailed || task.Status == model.ScrapeTaskCanceled {
		n, err := s.notifyScrapeRetries(s.repo.ScrapeTask.RetryBatch(ctx, []string{id}))
		if err == nil && n == 0 {
			return errors.New("该媒体已有活动任务或更新的手动匹配记录")
		}
		return err
	}
	// running 任务仅在其长时间无进展（>1h）时允许重试，作为卡死
	// 任务的逃生通道；正常执行中的任务仍拒绝重试以防双跑。
	stale := task.Status == model.ScrapeTaskRunning &&
		(task.StartedAt == nil || time.Since(*task.StartedAt) > time.Hour)
	if !stale {
		return errors.New("只有失败或已取消的任务可以重试")
	}
	if s.log != nil {
		s.log.Warn("retrying stuck running scrape task", zap.String("id", id))
	}
	task.Status = model.ScrapeTaskPending
	task.Error = ""
	task.RetryCount = 0
	task.StartedAt = nil
	task.FinishedAt = nil
	if err := s.repo.ScrapeTask.Update(ctx, task); err != nil {
		return err
	}
	s.notifyScrapeQueue()
	return nil
}

func (s *ScraperService) DeleteScrapeTask(ctx context.Context, id string) error {
	return s.repo.ScrapeTask.Delete(ctx, id)
}

func (s *ScraperService) BatchActionScrapeTasks(ctx context.Context, action string, ids []string) (int64, error) {
	s.queueMu.Lock()
	defer s.queueMu.Unlock()
	switch action {
	case "delete":
		return s.repo.ScrapeTask.DeleteBatch(ctx, ids)
	case "retry":
		return s.notifyScrapeRetries(s.repo.ScrapeTask.RetryBatch(ctx, ids))
	case "cancel":
		n, err := s.repo.ScrapeTask.CancelBatch(ctx, ids)
		if err == nil {
			for _, id := range ids {
				if cancel := s.manualRunning[id]; cancel != nil {
					cancel()
				}
			}
		}
		return n, err
	default:
		return 0, fmt.Errorf("不支持的操作: %s", action)
	}
}

func (s *ScraperService) ClearDoneScrapeTasks(ctx context.Context) (int64, error) {
	return s.repo.ScrapeTask.ClearDone(ctx)
}

func (s *ScraperService) ClearFinishedScrapeTasks(ctx context.Context) (int64, error) {
	return s.repo.ScrapeTask.ClearFinished(ctx)
}

func (s *ScraperService) ClearCanceledScrapeTasks(ctx context.Context) (int64, error) {
	return s.repo.ScrapeTask.ClearCanceled(ctx)
}

func (s *ScraperService) ClearFailedScrapeTasks(ctx context.Context) (int64, error) {
	return s.repo.ScrapeTask.ClearFailed(ctx)
}

func (s *ScraperService) RetryAllFailedScrapeTasks(ctx context.Context) (int64, error) {
	s.queueMu.Lock()
	defer s.queueMu.Unlock()
	return s.notifyScrapeRetries(s.repo.ScrapeTask.RetryAllFailed(ctx))
}

func (s *ScraperService) CancelPendingScrapeTasks(ctx context.Context) (int64, error) {
	s.queueMu.Lock()
	defer s.queueMu.Unlock()
	n, err := s.repo.ScrapeTask.CancelPending(ctx)
	if err == nil {
		for _, cancel := range s.manualRunning {
			cancel()
		}
	}
	return n, err
}
