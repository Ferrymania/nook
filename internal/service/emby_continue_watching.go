package service

import (
	"context"
	"strings"

	"github.com/Ferrymania/nook/internal/model"
)

const continueWatchingHistoryLimit = 200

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
	query := resumeQuery{
		userID: p.UserID, visibility: e.mediaVisibility(ctx, p.UserID),
		includeMovies: true, start: p.StartIndex, limit: p.Limit,
	}
	if p.ParentID != "" {
		query.matches = func(m *model.Media) bool {
			return resumeMatchesParent(ctx, e, p.ParentID, m.LibraryID, m.SeriesID, m)
		}
	}
	page, err := e.discoveryService().resumePage(ctx, query)
	if err != nil {
		return nil, err
	}
	items, err := e.resumePayloads(ctx, query, page)
	if err != nil {
		return nil, err
	}
	return map[string]any{"Items": items, "TotalRecordCount": int64(page.total), "StartIndex": p.StartIndex}, nil
}

// The anchor already supplies the library policy and most progress. A next
// episode can have older progress outside the window, or a saved zero position.
func (e *EmbyService) resumePayloads(ctx context.Context, q resumeQuery, page resumePage) ([]map[string]any, error) {
	var missing []string
	for i := range page.rows {
		id := page.rows[i].ID
		if page.history[id] == nil {
			missing = append(missing, id)
		}
	}
	if len(missing) > 0 {
		var histories []model.PlaybackHistory
		if err := e.repo.DB.WithContext(ctx).Select("media_id, position_ms, duration_ms, completed").
			Where("user_id = ? AND media_id IN ?", q.userID, missing).Find(&histories).Error; err != nil {
			return nil, err
		}
		for i := range histories {
			page.history[histories[i].MediaID] = &histories[i]
		}
	}
	if q.includeMovies {
		for i := range page.rows {
			m := &page.rows[i]
			if h := page.history[m.ID]; h != nil {
				page.rows[i] = *mediaWithHistoryDuration(m, h.DurationMs)
			}
		}
	}
	ctx = WithContentRatingPolicy(ctx, q.visibility.ContentRatingPolicy)
	items, err := e.payloadsForDistinctMedia(ctx, page.rows, q.userID)
	if err != nil {
		return nil, err
	}
	for i, item := range items {
		m := &page.rows[i]
		data, _ := item["UserData"].(map[string]any)
		favorite, _ := data["IsFavorite"].(bool)
		h := historyWithPayloadDuration(page.history[m.ID], item)
		item["UserData"] = applyNookUserData(data, page.settings[m.LibraryID].resumeHistory(h), favorite)
	}
	return e.withMediaGenres(ctx, q.userID, items)
}
