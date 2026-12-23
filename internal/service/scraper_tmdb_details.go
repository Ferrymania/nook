package service

import (
	"context"
	"strings"
	"time"

	"go.uber.org/zap"
	"gorm.io/gorm"

	"github.com/Ferrymania/nook/internal/model"
)

func (s *ScraperService) fetchAndSaveTMDbExtendedMetadata(ctx context.Context, mediaID string, tmdbID int, mediaType string) {
	detailCtx, cancel := context.WithTimeout(ctx, tmdbDetailsTimeout)
	checkedAt := time.Now()
	details, err := s.tmdb.GetDetails(detailCtx, tmdbID, mediaType)
	cancel()
	if err != nil {
		s.log.Warn("failed to get details from tmdb",
			zap.Int("tmdb_id", tmdbID),
			zap.String("type", mediaType),
			zap.Error(err))
		return
	}
	if details == nil {
		return
	}
	if mediaType == "movie" {
		if err := saveTMDbMovieCollection(ctx, s.repo.DB, s.tmdb, tmdbID, details.MovieCollection, checkedAt); err != nil {
			s.log.Warn("save TMDb movie collection failed", zap.Int("tmdb_id", tmdbID), zap.Error(err))
		} else {
			s.cache.DeletePrefix(ctx, embyCollectionCountPrefix)
		}
	}
	if m, err := s.repo.Media.FindByID(ctx, mediaID); err == nil && m != nil {
		lib, _ := s.repo.Library.FindByID(ctx, m.LibraryID)
		if err := s.saveContentRating(ctx, m, lib, details.ContentRating); err != nil {
			s.log.Warn("save content rating failed", zap.Error(err))
		}
	}
	updates := map[string]any{}
	if len(details.Languages) > 0 {
		updates["languages"] = strings.Join(details.Languages, ",")
	}
	if len(details.Countries) > 0 {
		updates["countries"] = strings.Join(details.Countries, ",")
	}
	if len(details.Genres) > 0 {
		updates["genres"] = strings.Join(details.Genres, ",")
	}
	if len(updates) > 0 {
		if err := s.repo.DB.WithContext(ctx).Model(&model.Media{}).Where("id = ?", mediaID).
			Updates(updates).Error; err != nil {
			s.log.Warn("failed to save tmdb extended metadata",
				zap.String("media_id", mediaID),
				zap.Int("tmdb_id", tmdbID),
				zap.Error(err))
		}
	}
	s.log.Debug("enrich: saved extended metadata",
		zap.String("media_id", mediaID),
		zap.Strings("languages", details.Languages),
		zap.Strings("countries", details.Countries),
		zap.Strings("genres", details.Genres))
}

func (s *ScraperService) fetchAndSaveTMDbEpisodeDetails(ctx context.Context, m *model.Media, tmdbID int, matchYear int, options ScrapeOptions) bool {
	if s == nil || s.tmdb == nil || !s.tmdb.Enabled() || m == nil || tmdbID <= 0 || m.EpisodeNum <= 0 {
		return false
	}
	episodeCtx, cancel := context.WithTimeout(ctx, tmdbDetailsTimeout)
	episode, err := s.tmdb.GetTVEpisodeDetails(episodeCtx, tmdbID, m.SeasonNum, m.EpisodeNum)
	cancel()
	if err != nil {
		s.log.Debug("failed to get tmdb episode details",
			zap.String("media_id", m.ID),
			zap.Int("tmdb_id", tmdbID),
			zap.Int("season", m.SeasonNum),
			zap.Int("episode", m.EpisodeNum),
			zap.Error(err))
		return false
	}
	if episode == nil {
		return false
	}
	updates := tmdbEpisodeMetadataUpdates(m, episode, matchYear, options)
	if len(updates) == 0 {
		return false
	}
	if err := s.repo.DB.WithContext(ctx).Model(&model.Media{}).Where("id = ?", m.ID).
		Updates(updates).Error; err != nil {
		s.log.Warn("failed to save tmdb episode metadata",
			zap.String("media_id", m.ID),
			zap.Int("tmdb_id", tmdbID),
			zap.Int("season", m.SeasonNum),
			zap.Int("episode", m.EpisodeNum),
			zap.Error(err))
		return false
	}
	return true
}

func tmdbEpisodeMetadataUpdates(m *model.Media, episode *TMDbEpisodeDetails, matchYear int, options ScrapeOptions) map[string]any {
	updates := map[string]any{}
	if episode == nil {
		return updates
	}
	// Keep original_name at series level. Per-episode names can split one show
	// into multiple cards because original_name participates in grouping.
	if strings.TrimSpace(episode.Name) != "" {
		updates["episode_title"] = strings.TrimSpace(episode.Name)
	}
	if strings.TrimSpace(episode.Overview) != "" {
		updates["overview"] = strings.TrimSpace(episode.Overview)
	}
	if strings.TrimSpace(episode.StillURL) != "" && options.episodeArtworkEnabled() {
		updates["episode_still_url"] = strings.TrimSpace(episode.StillURL)
	}
	if episode.Rating > 0 {
		updates["rating"] = episode.Rating
		updates["rating_source"] = "tmdb"
	}
	if episode.AirYear > 0 && matchYear <= 0 {
		updates["year"] = episode.AirYear
	}
	if m != nil && episode.Runtime > 0 && m.DurationSec <= 0 {
		// 等待 TMDB 返回时，入库探测可能已经写入实际时长。
		updates["duration_sec"] = gorm.Expr("CASE WHEN duration_sec > 0 THEN duration_sec ELSE ? END", episode.Runtime*60)
	}
	return updates
}

func (s *ScraperService) enrichDeferredEpisodeDetails(ctx context.Context, rows []model.Media, options ScrapeOptions) error {
	if s == nil || s.tmdb == nil || !s.tmdb.Enabled() {
		return nil
	}
	for i := range rows {
		if rows[i].EpisodeNum <= 0 {
			continue
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		media, err := s.repo.Media.FindByID(ctx, rows[i].ID)
		if err != nil || media == nil {
			s.log.Debug("deferred episode metadata media missing", zap.String("media_id", rows[i].ID), zap.Error(err))
			continue
		}
		if media.TMDbID <= 0 || media.EpisodeNum <= 0 {
			continue
		}
		lib, _ := s.repo.Library.FindByID(ctx, media.LibraryID)
		if !mediaIsEpisodic(media, lib) {
			continue
		}
		episodeCtx := withLibraryScrapeSettings(ctx, libraryScrapeSettings(lib))
		if !scrapeProviderSelected(episodeCtx, "tmdb") {
			continue
		}
		if err := s.waitScrapeTurn(episodeCtx); err != nil {
			return err
		}
		if s.fetchAndSaveTMDbEpisodeDetails(episodeCtx, media, media.TMDbID, media.Year, options) {
			s.writeScrapedMetadataFiles(ctx, media, lib, options)
			s.invalidateMediaCache(ctx)
		}
	}
	return nil
}

func (s *ScraperService) writeScrapedMetadataFiles(ctx context.Context, m *model.Media, lib *model.Library, options ScrapeOptions) {
	if usesSharedSeriesArtwork(m, lib) {
		// Export the shared paths, not the remote URLs/old episode copies.
		s.writeMediaArtworkFilesAfterScrape(ctx, m, lib, options)
		s.writeMediaNFOAfterScrape(ctx, m, lib)
		return
	}
	// Preserve existing movie export behavior.
	s.writeMediaNFOAfterScrape(ctx, m, lib)
	s.writeMediaArtworkFilesAfterScrape(ctx, m, lib, options)
}

func (s *ScraperService) writeMediaNFOAfterScrape(ctx context.Context, m *model.Media, lib *model.Library) {
	if s == nil || m == nil {
		return
	}
	cloudMedia := isCloudMediaPath(m.Path) || (lib != nil && isCloudMediaPath(lib.Path))
	if cloudMedia {
		return
	}
	refreshed, err := s.repo.Media.FindByID(ctx, m.ID)
	if err != nil || refreshed == nil {
		return
	}
	if path, err := WriteMediaNFO(refreshed); err != nil {
		s.log.Warn("write nfo after scrape failed", zap.String("media_id", m.ID), zap.Error(err))
	} else {
		s.log.Debug("write nfo after scrape", zap.String("media_id", m.ID), zap.String("path", path))
	}
}
