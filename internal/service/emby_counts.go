package service

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/Ferrymania/nook/internal/model"
)

const (
	embyMediaCountPrefix      = "media:emby:counts:items:"
	embyCollectionCountPrefix = "media:emby:counts:collections:"
)

// Counts and Views share only the collection count. Keep the more expensive
// series count warm when someone edits a collection.
func cachedEmbyCount[T any](ctx context.Context, e *EmbyService, prefix, userID string, load func(context.Context, embyVisibilityCacheEntry) (T, error)) (T, error) {
	var zero T
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	generation := e.cache.prefixGeneration(prefix)
	scope, err := e.userVisibility(ctx, userID)
	if err != nil {
		return zero, err
	}
	v := scope.visibility
	key := fmt.Sprintf("%s%d:%q:%t:%d:%t:%q", prefix, generation, userID, scope.admin, v.MaxContentRatingLevel, v.HideUnrated, v.AllowedLibraryIDs)
	if value, ok := e.cache.GetObject(key); ok {
		return value.(T), nil
	}

	result := e.countsFlight.DoChan(key, func() (any, error) {
		if value, ok := e.cache.GetObject(key); ok {
			return value, nil
		}
		// A disconnected first caller must not cancel the other waiters.
		loadCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 45*time.Second)
		defer cancel()
		value, err := load(loadCtx, scope)
		if err == nil && generation == e.cache.prefixGeneration(prefix) {
			e.cache.SetObject(key, value, time.Duration(e.mediaCacheTTLSeconds())*time.Second)
		}
		return value, err
	})
	select {
	case <-ctx.Done():
		return zero, ctx.Err()
	case r := <-result:
		if r.Err != nil {
			return zero, r.Err
		}
		return r.Val.(T), nil
	}
}

func (e *EmbyService) ItemCounts(ctx context.Context, userID string) (map[string]any, error) {
	collections, err := e.collectionCount(ctx, userID)
	if err != nil {
		return nil, err
	}
	counts, err := cachedEmbyCount(ctx, e, embyMediaCountPrefix, userID, e.loadMediaCounts)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"MovieCount":   counts.MovieCount,
		"BoxSetCount":  collections,
		"SeriesCount":  int(counts.SeriesCount),
		"EpisodeCount": counts.EpisodeCount,
		"ItemCount":    counts.ItemCount,
	}, nil
}

func (e *EmbyService) loadMediaCounts(ctx context.Context, scope embyVisibilityCacheEntry) (embyCountsCacheValue, error) {
	var counts embyCountsCacheValue
	ids := e.episodicLibraryIDs(ctx)
	q := scope.visibility.applyToMedia(e.repo.DB.WithContext(ctx).Model(&model.Media{}))
	err := q.Select(`COUNT(*) AS item_count,
		COUNT(*) FILTER (WHERE ?) AS movie_count,
		COUNT(*) FILTER (WHERE ?) AS episode_count`,
		embyMoviePredicate(ids), embyEpisodePredicate(ids)).Scan(&counts).Error
	if err != nil || counts.ItemCount == 0 {
		return counts, err
	}
	counts.SeriesCount, err = e.countVisibleSeries(ctx, scope.visibility)
	return counts, err
}

func (e *EmbyService) countVisibleSeries(ctx context.Context, visibility MediaVisibility) (int64, error) {
	// Stream only the grouping fields. Mixed libraries may have series even
	// when EpisodeCount is zero, so keep the existing season/episode filter.
	q := e.repo.DB.WithContext(ctx).Model(&model.Media{}).
		Select("COALESCE(series_id, ''), COALESCE(library_id, ''), path, title, COALESCE(original_name, '')").
		Where("season_num > 0 OR episode_num > 0")
	rows, err := visibility.applyToMedia(q).Rows()
	if err != nil {
		return 0, err
	}
	defer rows.Close()

	seen := map[string]struct{}{}
	type folder struct{ library, dir string }
	grouped := map[folder]bool{}
	var m model.Media
	for rows.Next() {
		if err := rows.Scan(&m.SeriesID, &m.LibraryID, &m.Path, &m.Title, &m.OriginalName); err != nil {
			return 0, err
		}
		if id := strings.TrimSpace(m.SeriesID); id != "" {
			seen[id] = struct{}{}
			continue
		}
		// Only skip siblings when the directory determines the series.
		// Generic folders like /tv can contain multiple unrelated titles.
		dir, _ := filepath.Split(strings.TrimSpace(m.Path))
		f := folder{m.LibraryID, dir}
		if grouped[f] {
			continue
		}
		if name := inferSeriesNameFromPath(m.Path); name != "" {
			seen[seriesMetadataStorageID(stableEmbyID(embyVirtualSeriesPrefix, m.LibraryID, name))] = struct{}{}
			grouped[f] = true
		} else {
			seen[seriesMetadataStorageID(e.seriesIDForMedia(ctx, &m))] = struct{}{}
		}
	}
	return int64(len(seen)), rows.Err()
}
