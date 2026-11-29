package service

import (
	"context"
	"strings"

	"github.com/Ferrymania/nook/internal/model"
)

const continueWatchingHistoryLimit = 200

type continueWatchingSlot struct {
	media *model.Media
	item  map[string]any
}

// continueWatchingItems is the dedicated home feed. IsResumable remains the
// raw in-progress query; only Resume also includes an unstarted next episode.
func (e *EmbyService) continueWatchingItems(ctx context.Context, p ItemsParams) (map[string]any, error) {
	if p.Limit <= 0 || p.Limit > 100 {
		p.Limit = 50
	}
	if p.StartIndex < 0 {
		p.StartIndex = 0
	}
	if strings.TrimSpace(p.UserID) == "" {
		return emptyItemsEnvelope(p.StartIndex), nil
	}
	var histories []model.PlaybackHistory
	if err := e.repo.DB.WithContext(ctx).
		Where("user_id = ? AND (position_ms > 0 OR completed = ?)", p.UserID, true).
		Where("media_id IN (?)", e.repo.DB.Model(&model.Media{}).Select("id")).
		Order("watched_at desc, id asc").Limit(continueWatchingHistoryLimit).
		Find(&histories).Error; err != nil {
		return nil, err
	}
	var err error
	histories, err = filterResumeHistories(ctx, e.repo, histories, true)
	if err != nil {
		return nil, err
	}
	localIDs := make([]string, 0, len(histories))
	for _, h := range histories {
		localIDs = append(localIDs, h.MediaID)
	}
	var rows []model.Media
	if len(localIDs) > 0 {
		q := e.repo.DB.WithContext(ctx).Where("id IN ?", localIDs)
		if err := e.applyUserMediaVisibility(ctx, q, p.UserID).Find(&rows).Error; err != nil {
			return nil, err
		}
	}
	ctx = e.withPayloadCache(ctx)
	e.prefetchPayloadCache(ctx, rows)
	local := make(map[string]*model.Media, len(rows))
	for i := range rows {
		m := &rows[i]
		if resumeMatchesParent(ctx, e, p.ParentID, m.LibraryID, m.SeriesID, m) {
			local[m.ID] = m
		}
	}
	scopedHistories := make([]model.PlaybackHistory, 0, len(histories))
	for _, h := range histories {
		if local[h.MediaID] != nil {
			scopedHistories = append(scopedHistories, h)
		}
	}
	nextRows, err := e.discoveryService().nextUpFromHistories(ctx, p.UserID, continueWatchingHistoryLimit, e.mediaVisibility(ctx, p.UserID), scopedHistories)
	if err != nil {
		return nil, err
	}
	next := make(map[string]*model.Media, len(nextRows))
	for i := range nextRows {
		m := &nextRows[i]
		if resumeMatchesParent(ctx, e, p.ParentID, m.LibraryID, m.SeriesID, m) {
			next[seriesGroupKey(m)] = m
		}
	}

	slots := make([]*continueWatchingSlot, 0, len(histories))
	seen := map[string]bool{}
	for _, h := range histories {
		if m := local[h.MediaID]; m != nil {
			group := "local-item:" + m.ID
			if mediaIsEpisode(m) {
				group = "local-series:" + seriesGroupKey(m)
			}
			if seen[group] {
				continue
			}
			// Claim a series even when it is finished, so old partial histories
			// cannot resurrect an episode after the most recent one was completed.
			seen[group] = true
			if mediaIsEpisode(m) {
				m = next[seriesGroupKey(m)]
			} else if h.Completed {
				continue
			}
			if m != nil {
				slots = append(slots, &continueWatchingSlot{media: m})
			}
			continue
		}

	}
	if err := e.fillContinueWatchingLocal(ctx, p.UserID, slots); err != nil {
		return nil, err
	}

	items := make([]map[string]any, 0, len(slots))
	for _, slot := range slots {
		items = append(items, slot.item)
	}
	return map[string]any{"Items": pageSlice(items, p.StartIndex, p.Limit), "TotalRecordCount": int64(len(items)), "StartIndex": p.StartIndex}, nil
}

func (e *EmbyService) fillContinueWatchingLocal(ctx context.Context, userID string, slots []*continueWatchingSlot) error {
	ids := []string{}
	rows := []model.Media{}
	for _, slot := range slots {
		if slot.media != nil {
			ids = append(ids, slot.media.ID)
			rows = append(rows, *slot.media)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	e.prefetchPayloadCache(ctx, rows)
	var histories []model.PlaybackHistory
	if err := e.repo.DB.WithContext(ctx).Where("user_id = ? AND media_id IN ?", userID, ids).Find(&histories).Error; err != nil {
		return err
	}
	byID := map[string]*model.PlaybackHistory{}
	for i := range histories {
		byID[histories[i].MediaID] = &histories[i]
	}
	var favorites []model.Favorite
	if err := e.repo.DB.WithContext(ctx).Where("user_id = ? AND media_id IN ?", userID, ids).Find(&favorites).Error; err != nil {
		return err
	}
	favs := map[string]bool{}
	for _, f := range favorites {
		favs[f.MediaID] = true
	}
	for _, slot := range slots {
		if slot.media == nil {
			continue
		}
		m := slot.media
		h := byID[m.ID]
		position := int64(0)
		if h != nil {
			position = h.PositionMs
			m = mediaWithHistoryDuration(m, h.DurationMs)
		}
		slot.item = e.itemPayload(ctx, m, favs[m.ID], position, false)
		slot.item["UserData"] = applyNookUserData(slot.item["UserData"], h, favs[m.ID])
	}
	return nil
}
