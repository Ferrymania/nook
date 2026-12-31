package service

import (
	"context"
	"sort"
	"strings"
	"time"

	"go.uber.org/zap"
	"gorm.io/gorm"

	"github.com/Ferrymania/nook/internal/model"
)

type embySeriesGroup struct {
	model.ContentRatingPolicy
	model.ContentRating
	ID                 string
	LibraryID          string
	Name               string
	PosterURL          string
	BackdropURL        string
	Overview           string
	Rating             float32
	Year               int
	ReleaseDate        string
	TMDbID             int
	BangumiID          int
	TheTVDBID          string
	DoubanID           string
	CreatedAt          time.Time
	DateLastMediaAdded time.Time
	Episodes           []model.Media
}

type embySeasonGroup struct {
	ID        string
	SeriesID  string
	LibraryID string
	Name      string
	SeasonNum int
	Series    embySeriesGroup
	Episodes  []model.Media
}

func (e *EmbyService) findSeriesGroup(ctx context.Context, id, userID string) (embySeriesGroup, bool, error) {
	if strings.TrimSpace(id) == "" {
		return embySeriesGroup{}, false, nil
	}
	visibility := e.mediaVisibility(ctx, userID)
	if strings.HasPrefix(id, embyVirtualSeriesPrefix) {
		if group, ok := e.cachedSeriesGroup(id); ok && !group.Restricted() && !visibility.Restricted() && LibraryIDAllowed(visibility, group.LibraryID) {
			return group, true, nil
		}
	}
	return e.loadSeriesGroup(ctx, id, "", visibility)
}

// A scan or rematch may leave part of a show unlinked. Read only identity
// columns for those rows, then fetch full records for the requested show.
func (e *EmbyService) loadSeriesGroup(ctx context.Context, id, requestedSeason string, visibility MediaVisibility) (embySeriesGroup, bool, error) {
	ctx = WithContentRatingPolicy(ctx, visibility.ContentRatingPolicy)
	episodes := func() *gorm.DB {
		return visibility.applyToMedia(e.repo.DB.WithContext(ctx).Model(&model.Media{}).
			Where("season_num > 0 OR episode_num > 0"))
	}
	var unlinkedIDs []string
	if id == "" || strings.HasPrefix(id, embyVirtualSeriesPrefix) {
		var keys []model.Media
		if err := episodes().Where("series_id IS NULL OR series_id = ''").
			Select("id, library_id, title, original_name, scrape_status, path, season_num").
			Limit(embySeriesGroupingLimit).Find(&keys).Error; err != nil {
			return embySeriesGroup{}, false, err
		}
		if id == "" {
			for i := range keys {
				if e.seasonIDForMedia(ctx, &keys[i]) == requestedSeason {
					id = e.seriesIDForMedia(ctx, &keys[i])
					break
				}
			}
			if id == "" {
				return embySeriesGroup{}, false, nil
			}
		}
		for i := range keys {
			if e.seriesIDForMedia(ctx, &keys[i]) == id {
				unlinkedIDs = append(unlinkedIDs, keys[i].ID)
			}
		}
	}
	var rows []model.Media
	scope := e.repo.DB.Where("series_id = ?", seriesMetadataStorageID(id))
	if len(unlinkedIDs) > 0 {
		scope = scope.Or("id IN ?", unlinkedIDs)
	}
	q := episodes().Where(scope)
	if err := q.Order("media.season_num asc, media.episode_num asc, media.episode_fraction asc, media.created_at asc").Limit(embySeriesGroupingLimit).Find(&rows).Error; err != nil {
		return embySeriesGroup{}, false, err
	}
	for _, group := range e.seriesGroupsFromMedia(ctx, rows) {
		if group.ID == id {
			e.rememberSeriesGroup(group)
			return group, true, nil
		}
	}
	if !strings.HasPrefix(id, embyVirtualSeriesPrefix) {
		if series, err := e.repo.Series.FindByID(ctx, id); err != nil {
			return embySeriesGroup{}, false, err
		} else if series != nil {
			if !LibraryIDAllowed(visibility, series.LibraryID) || !visibility.AllowsContentRating(series.ContentRatingLevel) {
				return embySeriesGroup{}, false, nil
			}
			return embySeriesGroup{
				ID:                  series.ID,
				ContentRating:       series.ContentRating,
				ContentRatingPolicy: contentRatingPolicyFromContext(ctx),
				LibraryID:           series.LibraryID,
				Name:                series.Title,
				PosterURL:           series.PosterURL,
				BackdropURL:         series.BackdropURL,
				Overview:            series.Overview,
				Rating:              series.Rating,
				Year:                series.Year,
				TMDbID:              series.TMDbID,
				BangumiID:           series.BangumiID,
				TheTVDBID:           series.TheTVDBID,
				DoubanID:            series.DoubanID,
				CreatedAt:           series.CreatedAt,
				DateLastMediaAdded:  series.CreatedAt,
			}, true, nil
		}
	}
	return embySeriesGroup{}, false, nil
}

func (e *EmbyService) findSeasonGroup(ctx context.Context, id, userID string) (embySeasonGroup, bool, error) {
	if strings.TrimSpace(id) == "" || !strings.HasPrefix(id, embyVirtualSeasonPrefix) {
		return embySeasonGroup{}, false, nil
	}
	visibility := e.mediaVisibility(ctx, userID)
	if season, ok := e.cachedSeasonGroup(id); ok && !season.Series.Restricted() && !visibility.Restricted() && LibraryIDAllowed(visibility, season.LibraryID) {
		return season, true, nil
	}
	// Season IDs are hashes of the public series ID and season number.
	// Resolve the parent from distinct keys, never from full episode payloads.
	var candidates []model.Media
	q := e.repo.DB.WithContext(ctx).Model(&model.Media{}).
		Select("DISTINCT series_id, library_id, title, season_num").
		Where("series_id <> '' AND (season_num > 0 OR episode_num > 0)")
	if err := visibility.applyToMedia(q).Find(&candidates).Error; err != nil {
		return embySeasonGroup{}, false, err
	}
	parentID := ""
	parents := make(map[string]struct{})
	for i := range candidates {
		candidate := &candidates[i]
		publicID := e.seriesIDForMedia(ctx, candidate)
		if seasonID(publicID, candidate.SeasonNum) == id {
			parentID = publicID
			break
		}
		parents[publicID] = struct{}{}
	}
	// A special directory can override even a positive stored season number.
	// Check these hashes once per show, then verify against the actual paths.
	if parentID == "" {
	specials:
		for publicID := range parents {
			for _, n := range embySeasonCandidates(0) {
				if seasonID(publicID, n) == id {
					parentID = publicID
					break specials
				}
			}
		}
	}
	group, found, err := e.loadSeriesGroup(ctx, parentID, id, visibility)
	if err != nil || !found {
		return embySeasonGroup{}, false, err
	}
	for _, season := range e.seasonsForSeries(group) {
		if season.ID == id {
			return season, true, nil
		}
	}
	return embySeasonGroup{}, false, nil
}

func (e *EmbyService) seriesGroupsFromMedia(ctx context.Context, rows []model.Media) []embySeriesGroup {
	groups := e.groupSeriesRows(ctx, rows)
	metadata, err := seriesMetadataForGroups(ctx, e.repo, groups)
	if err != nil && e.log != nil {
		e.log.Warn("load series metadata failed", zap.Error(err))
	}
	applySeriesMetadata(groups, metadata)
	return groups
}

func (e *EmbyService) groupSeriesRows(ctx context.Context, rows []model.Media) []embySeriesGroup {
	byID := map[string]*embySeriesGroup{}
	order := []string{}
	for _, row := range rows {
		row := row
		seriesID := e.seriesIDForMedia(ctx, &row)
		group, ok := byID[seriesID]
		if !ok {
			group = &embySeriesGroup{
				ID:                  seriesID,
				ContentRatingPolicy: contentRatingPolicyFromContext(ctx),
				LibraryID:           row.LibraryID,
				Name:                e.seriesNameForMedia(ctx, &row),
				Year:                row.Year,
				ReleaseDate:         row.ReleaseDate,
				TMDbID:              row.TMDbID,
				BangumiID:           row.BangumiID,
				TheTVDBID:           row.TheTVDBID,
				DoubanID:            row.DoubanID,
				CreatedAt:           row.CreatedAt,
				DateLastMediaAdded:  row.CreatedAt,
			}
			byID[seriesID] = group
			order = append(order, seriesID)
		}
		if row.CreatedAt.Before(group.CreatedAt) || group.CreatedAt.IsZero() {
			group.CreatedAt = row.CreatedAt
		}
		if row.CreatedAt.After(group.DateLastMediaAdded) {
			group.DateLastMediaAdded = row.CreatedAt
		}
		if strings.TrimSpace(row.ReleaseDate) != "" && mediaReleaseSortTime(row).After(embySeriesReleaseSortTime(*group)) {
			group.ReleaseDate = row.ReleaseDate
			if row.Year > 0 {
				group.Year = row.Year
			}
		} else if group.ReleaseDate == "" && group.Year == 0 && row.Year > 0 {
			group.Year = row.Year
		}
		if group.PosterURL == "" && row.PosterURL != "" {
			group.PosterURL = row.PosterURL
		}
		if group.BackdropURL == "" && row.BackdropURL != "" && row.BackdropURL != row.EpisodeStillURL && !legacyTMDbEpisodeStill(&row, row.BackdropURL) {
			group.BackdropURL = row.BackdropURL
		}
		if group.Overview == "" && row.Overview != "" {
			group.Overview = row.Overview
		}
		if group.Rating == 0 && row.Rating > 0 {
			group.Rating = row.Rating
		}
		if group.Year == 0 && row.Year > 0 {
			group.Year = row.Year
		}
		group.Episodes = append(group.Episodes, row)
	}
	groups := make([]embySeriesGroup, 0, len(order))
	for _, id := range order {
		group := *byID[id]
		sort.SliceStable(group.Episodes, func(i, j int) bool {
			if group.Episodes[i].SeasonNum != group.Episodes[j].SeasonNum {
				return group.Episodes[i].SeasonNum < group.Episodes[j].SeasonNum
			}
			if group.Episodes[i].EpisodeNum != group.Episodes[j].EpisodeNum {
				return group.Episodes[i].EpisodeNum < group.Episodes[j].EpisodeNum
			}
			if group.Episodes[i].EpisodeFraction != group.Episodes[j].EpisodeFraction {
				return group.Episodes[i].EpisodeFraction < group.Episodes[j].EpisodeFraction
			}
			return group.Episodes[i].CreatedAt.Before(group.Episodes[j].CreatedAt)
		})
		// Use the first rated episode in playback order when no series-level
		// certificate is available. Query sort order must not change the rating.
		for _, episode := range group.Episodes {
			if strings.TrimSpace(episode.OfficialRating) != "" {
				group.ContentRating = episode.ContentRating
				break
			}
		}
		groups = append(groups, group)
	}
	return groups
}

func applySeriesMetadata(groups []embySeriesGroup, metadata map[string]model.Series) {
	for i := range groups {
		if row, ok := metadata[seriesMetadataStorageID(groups[i].ID)]; ok {
			groups[i].PosterURL, groups[i].BackdropURL = row.PosterURL, row.BackdropURL
			if strings.TrimSpace(row.OfficialRating) != "" && groups[i].AllowsContentRating(row.ContentRatingLevel) {
				groups[i].ContentRating = row.ContentRating
			}
			groups[i].Overview, groups[i].Rating, groups[i].Year = row.Overview, row.Rating, row.Year
			if row.TMDbID > 0 {
				groups[i].TMDbID = row.TMDbID
			}
			if row.BangumiID > 0 {
				groups[i].BangumiID = row.BangumiID
			}
			groups[i].TheTVDBID = firstText(row.TheTVDBID, groups[i].TheTVDBID)
			groups[i].DoubanID = firstText(row.DoubanID, groups[i].DoubanID)
		}
	}
}

func (e *EmbyService) seasonsForSeries(series embySeriesGroup) []embySeasonGroup {
	bySeason := map[int]*embySeasonGroup{}
	order := []int{}
	for _, episode := range series.Episodes {
		seasonNum := embySeasonNumForMedia(&episode)
		season, ok := bySeason[seasonNum]
		if !ok {
			season = &embySeasonGroup{
				ID:        seasonID(series.ID, seasonNum),
				SeriesID:  series.ID,
				LibraryID: series.LibraryID,
				Name:      seasonName(seasonNum),
				SeasonNum: seasonNum,
				Series:    series,
			}
			bySeason[seasonNum] = season
			order = append(order, seasonNum)
		}
		season.Episodes = append(season.Episodes, episode)
	}
	sort.SliceStable(order, func(i, j int) bool {
		return embySeasonSortOrder(order[i]) < embySeasonSortOrder(order[j])
	})
	out := make([]embySeasonGroup, 0, len(order))
	for _, seasonNum := range order {
		out = append(out, *bySeason[seasonNum])
	}
	return out
}
