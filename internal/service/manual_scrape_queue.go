package service

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"github.com/Ferrymania/nook/internal/model"
)

var (
	ErrScrapeActive       = errors.New("已有刮削任务正在处理所选媒体，请在刮削队列查看进度或取消后再提交")
	ErrInvalidManualMatch = errors.New("手动匹配参数无效")
)

// EnqueueManualMatch stores the selection before acknowledging the request.
// Reject overlapping batches as a whole, including resubmissions after some
// episodes have finished. Never silently substitute a pending automatic match.
func (s *ScraperService) EnqueueManualMatch(ctx context.Context, ids []string, req ManualScrapeRequest) (string, error) {
	provider := strings.ToLower(strings.TrimSpace(req.Source))
	kind := normalizeMetadataMediaType(req.MediaType)
	var matchID int
	switch provider {
	case "tmdb":
		matchID = req.TMDbID
		if kind == "anime" || kind == "variety" {
			kind = "tv"
		}
	case "bangumi":
		matchID, kind = req.BangumiID, "anime"
	case "thetvdb":
		matchID, _ = strconv.Atoi(strings.TrimPrefix(strings.TrimSpace(req.TheTVDBID), "series-"))
		kind = "tv"
	}
	if len(ids) == 0 || matchID <= 0 || kind == "" {
		return "", fmt.Errorf("%w，请重新选择有效的刮削源、媒体类型和条目 ID", ErrInvalidManualMatch)
	}
	options, err := s.queuedScrapeOptions(ctx, ScrapeOptions{EpisodeArtwork: req.EpisodeArtworkOption()})
	if err != nil {
		return "", err
	}
	batchID := uuid.NewString()
	tasks := make([]model.ScrapeTask, 0, len(ids))
	var media []model.Media
	if err := s.repo.DB.WithContext(ctx).Select("id", "library_id", "title", "path").
		Where("id IN ?", ids).Find(&media).Error; err != nil {
		return "", err
	}
	if len(media) != len(ids) {
		return "", fmt.Errorf("%w，请刷新媒体列表后重试", ErrInvalidManualMatch)
	}
	libs := map[string]*model.Library{}
	for i := range media {
		m := &media[i]
		lib := libs[m.LibraryID]
		if lib == nil {
			lib, err = s.repo.Library.FindByID(ctx, m.LibraryID)
			if err != nil {
				return "", err
			}
			if lib == nil {
				return "", ErrInvalidManualMatch
			}
			libs[m.LibraryID] = lib
		}
		tasks = append(tasks, model.ScrapeTask{
			MediaID: m.ID, LibraryID: m.LibraryID, LibraryName: lib.Name, MediaType: kind,
			MediaTitle: m.Title, MediaPath: m.Path, Status: model.ScrapeTaskPending,
			EpisodeImages: options.episodeArtworkEnabled(), RefreshMatched: true,
			ManualBatchID: batchID, ManualMatchID: matchID, Provider: provider,
		})
	}
	s.queueMu.Lock()
	defer s.queueMu.Unlock()
	active, err := s.repo.ScrapeTask.FindActiveByMediaIDs(ctx, ids)
	if err != nil {
		return "", err
	}
	if len(active) > 0 {
		return "", ErrScrapeActive
	}
	if err := s.repo.ScrapeTask.CreateBatch(ctx, tasks); err != nil {
		return "", err
	}
	s.notifyScrapeQueue()
	return batchID, nil
}

// A claimed task can wait behind another episode in the worker. Check for
// cancellation before starting and arm a fresh deadline for this episode only.
func (s *ScraperService) runManualTask(parent context.Context, task *model.ScrapeTask, options ScrapeOptions) (*model.Media, error) {
	if task.ManualMatchID <= 0 {
		return nil, ErrInvalidManualMatch
	}
	s.queueMu.Lock()
	current, err := s.repo.ScrapeTask.FindByID(parent, task.ID)
	if err != nil || current == nil || current.Status != model.ScrapeTaskRunning {
		s.queueMu.Unlock()
		if err != nil {
			return nil, err
		}
		return nil, context.Canceled
	}
	ctx, cancel := context.WithTimeout(parent, ManualMatchTimeout)
	if s.manualRunning == nil {
		s.manualRunning = make(map[string]context.CancelFunc)
	}
	s.manualRunning[task.ID] = cancel
	s.queueMu.Unlock()
	defer func() {
		cancel()
		s.queueMu.Lock()
		delete(s.manualRunning, task.ID)
		s.queueMu.Unlock()
	}()
	// GetTVMatch already includes the series details. Episode lookups remain per item.
	options.hasTMDbTVDetails = task.Provider == "tmdb" && task.MediaType == "tv"
	media, err := s.applyManualMatch(ctx, task.MediaID, options, func(ctx context.Context) (*Match, error) {
		return s.queuedManualMatch(ctx, task)
	})
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return media, err
}

// ManualBatchAction acts across pages, without affecting other queue entries.
func (s *ScraperService) ManualBatchAction(ctx context.Context, batchID, action string) (int64, error) {
	var statuses []string
	switch action {
	case "cancel":
		statuses = []string{model.ScrapeTaskPending, model.ScrapeTaskRunning}
	case "retry":
		statuses = []string{model.ScrapeTaskFailed}
	default:
		return 0, errors.New("不支持的手动匹配操作")
	}
	if batchID == "" {
		return 0, ErrInvalidManualMatch
	}
	var ids []string
	if err := s.repo.DB.WithContext(ctx).Model(&model.ScrapeTask{}).
		Where("manual_batch_id = ? AND status IN ?", batchID, statuses).Pluck("id", &ids).Error; err != nil {
		return 0, err
	}
	return s.BatchActionScrapeTasks(ctx, action, ids)
}

type ManualBatchProgress struct {
	BatchID  string `json:"batch_id"`
	Title    string `json:"title"`
	Total    int    `json:"total"`
	Done     int    `json:"done"`
	Failed   int    `json:"failed"`
	Canceled int    `json:"canceled"`
}

// Count the entire batch, not just the episodes on this queue page.
func (s *ScraperService) manualBatchProgress(ctx context.Context, tasks []model.ScrapeTask) ([]ManualBatchProgress, error) {
	var ids []string
	seen := map[string]bool{}
	for _, t := range tasks {
		if t.ManualBatchID != "" && !seen[t.ManualBatchID] {
			ids = append(ids, t.ManualBatchID)
			seen[t.ManualBatchID] = true
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	var batches []ManualBatchProgress
	err := s.repo.DB.WithContext(ctx).Model(&model.ScrapeTask{}).
		Select(`manual_batch_id AS batch_id, MAX(media_title) AS title, COUNT(*) AS total,
		SUM(CASE WHEN status = 'done' THEN 1 ELSE 0 END) AS done,
		SUM(CASE WHEN status = 'failed' THEN 1 ELSE 0 END) AS failed,
		SUM(CASE WHEN status = 'canceled' THEN 1 ELSE 0 END) AS canceled`).
		Where("manual_batch_id IN ?", ids).Group("manual_batch_id").Order("MAX(created_at) DESC").Scan(&batches).Error
	return batches, err
}

// Share only successful lookups within a batch. A retry after a provider
// outage must be able to fetch the selection immediately.
func (s *ScraperService) queuedManualMatch(ctx context.Context, task *model.ScrapeTask) (*Match, error) {
	key := fmt.Sprintf("manual:%s:%s:%s:%d:%s", task.ManualBatchID, task.Provider, task.MediaType, task.ManualMatchID, tmdbMetadataLanguage(ctx))
	if match, ok := s.lookupCache.get(key); ok {
		return match, nil
	}
	load := func() (any, error) {
		if match, ok := s.lookupCache.get(key); ok {
			return match, nil
		}
		match, err := s.fetchManualSelection(ctx, task)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err != nil {
			return nil, err
		}
		s.lookupCache.set(key, match)
		return match, nil
	}
	value, err, shared := s.manualLookup.Do(key, load)
	// Canceling the first episode must not cancel other callers sharing its lookup.
	if shared && ctx.Err() == nil && (err == context.Canceled || err == context.DeadlineExceeded) {
		value, err, _ = s.manualLookup.Do(key, load)
	}
	if err != nil {
		return nil, err
	}
	return cloneMatch(value.(*Match)), nil
}

// TMDB movie and TV IDs can overlap. Never fall back to another type or a title search.
func (s *ScraperService) fetchManualSelection(ctx context.Context, task *model.ScrapeTask) (*Match, error) {
	id := task.ManualMatchID
	var match *Match
	var err error
	var foundID int
	switch {
	case task.Provider == "tmdb" && s.tmdb != nil && s.tmdb.Enabled():
		switch task.MediaType {
		case "movie":
			match, err = s.tmdb.GetMovieMatch(ctx, id)
		case "tv":
			match, err = s.tmdb.GetTVMatch(ctx, id)
		default:
			return nil, ErrInvalidManualMatch
		}
		if match != nil {
			foundID = match.TMDbID
		}
	case task.Provider == "bangumi" && s.bangumi != nil && s.bangumi.Enabled():
		match, err = s.bangumi.GetSubject(ctx, id)
		if match != nil {
			foundID = match.BangumiID
		}
	case task.Provider == "thetvdb" && s.thetvdb != nil && s.thetvdb.Enabled():
		match, err = s.thetvdb.GetSeriesMatchByID(ctx, strconv.Itoa(id))
		if match != nil {
			foundID, _ = strconv.Atoi(match.TheTVDBID)
		}
	default:
		return nil, fmt.Errorf("刮削源 %s 不可用，请检查配置后重试", task.Provider)
	}
	if err != nil {
		return nil, fmt.Errorf("获取 %s 条目 %d 失败: %w", task.Provider, id, redactSensitiveError(err))
	}
	if match == nil || foundID != id || strings.TrimSpace(match.Title) == "" {
		return nil, fmt.Errorf("未获取到指定的 %s 条目 %d", task.Provider, id)
	}
	match.Provider = task.Provider
	return match, nil
}
