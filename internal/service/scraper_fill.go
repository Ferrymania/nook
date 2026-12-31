package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/Ferrymania/nook/internal/model"
)

// Only automatic scans honor this cooldown. A user can explicitly retry a
// failed request or ask for another pass after fixing a provider or an ID.
func (s *ScraperService) recentFills(ctx context.Context, options ScrapeOptions) *gorm.DB {
	now := time.Now()
	return s.repo.DB.WithContext(ctx).Model(&model.ScrapeTask{}).
		Where("mode = ? AND episode_images = ?", ScrapeMissing, options.episodeArtworkEnabled()).
		Where("(status = ? AND finished_at > ?) OR (status = ? AND finished_at > ?)",
			model.ScrapeTaskDone, now.Add(-24*time.Hour), model.ScrapeTaskFailed, now.Add(-time.Hour))
}

func (s *ScraperService) canFillEpisodes(ctx context.Context, lib *model.Library) bool {
	return s.tmdb != nil && scrapeProviderSelected(withLibraryScrapeSettings(ctx, libraryScrapeSettings(lib)), "tmdb") && s.tmdb.Enabled()
}

func needsMetadataFill(lib *model.Library, m *model.Media, options ScrapeOptions, episodes bool) bool {
	if mediaIsEpisodic(m, lib) {
		if m.EpisodeNum <= 0 || m.SeasonNum < 0 || m.EpisodeFraction != 0 || !episodes {
			return false
		}
		return strings.TrimSpace(m.EpisodeTitle) == "" || strings.TrimSpace(m.Overview) == "" || m.DurationSec <= 0 ||
			m.Rating <= 0 || (options.episodeArtworkEnabled() && m.EpisodeStillURL == "")
	}
	return m.Title == "" || m.Year <= 0 || strings.TrimSpace(m.Overview) == "" || m.Rating <= 0 || m.PosterURL == "" || m.BackdropURL == "" || m.Genres == ""
}

type cachedSeason struct {
	episodes map[int]*TMDbEpisodeDetails
	err      error
}

// Share one immutable season response across queue workers and subsequent
// episodes. A short negative cache avoids 100 identical calls on an outage.
func (s *ScraperService) seasonEpisode(ctx context.Context, id, season, number int) (*TMDbEpisodeDetails, error) {
	if s.tmdb == nil || !s.tmdb.Enabled() || !scrapeProviderSelected(ctx, "tmdb") {
		return nil, errors.New("未启用 TMDb 分集资料")
	}
	key := fmt.Sprintf("scrape:season:%s:%s:%d:%d", s.tmdb.resolveBaseURL(ctx), tmdbMetadataLanguage(ctx), id, season)
	value, err, _ := s.seasonLookup.Do(key, func() (any, error) {
		if cached, ok := s.cache.GetObject(key); ok {
			return cached, nil
		}
		request, cancel := context.WithTimeout(ctx, tmdbDetailsTimeout)
		defer cancel()
		episodes, err := s.tmdb.getSeasonEpisodes(request, id, season)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		entry := cachedSeason{episodes, err}
		ttl := 15 * time.Minute
		if err != nil {
			ttl = time.Minute
		}
		s.cache.SetObject(key, entry, ttl)
		return entry, nil
	})
	if err != nil {
		return nil, err
	}
	entry := value.(cachedSeason)
	if entry.err != nil {
		return nil, entry.err
	}
	episode := entry.episodes[number]
	if episode == nil {
		return nil, fmt.Errorf("TMDb 未收录 S%02dE%02d", season, number)
	}
	return episode, nil
}

// Never run the normal replace/export/probe path for an already matched item.
// The write is conditional so a concurrent user edit cannot be overwritten.
func (s *ScraperService) fillMatchedMetadata(ctx context.Context, m *model.Media, lib *model.Library, options ScrapeOptions) error {
	if !needsMetadataFill(lib, m, options, true) {
		return nil
	}
	updates := map[string]any{}
	if mediaIsEpisodic(m, lib) {
		id := m.TMDbID
		if id <= 0 {
			match := s.findFillMatch(ctx, m, lib)
			if match == nil || match.TMDbID <= 0 || normalizeMetadataMediaType(match.MediaType) != "tv" {
				return errors.New("缺少可确认的 TMDb 整剧 ID")
			}
			id = match.TMDbID
			updates["tm_db_id"] = id
		}
		episode, err := s.seasonEpisode(ctx, id, m.SeasonNum, m.EpisodeNum)
		if err != nil {
			return err
		}
		options.recordProvider("tmdb")
		var local *LocalMetadata
		if preferLocalNFO(lib) && !isMediaURI(m.Path) && (m.Overview != "" || m.Rating > 0) {
			local, _ = ReadLocalMetadata(m.Path, lib.Path, true)
		}
		for k, v := range missingEpisodeFields(m, episode, local, options) {
			updates[k] = v
		}
	} else {
		match := s.findFillMatch(ctx, m, lib)
		if match == nil {
			return errors.New("未找到可补充的影片资料")
		}
		options.recordProvider(match.Provider)
		updates = missingMovieFields(m, match)
	}
	if len(updates) == 0 {
		return nil
	}
	result := s.repo.DB.WithContext(ctx).Model(&model.Media{}).Where("id = ? AND updated_at = ?", m.ID, m.UpdatedAt).Updates(updates)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return errors.New("资料已变更，请重新补全")
	}
	s.cache.invalidateLibraryMedia(m.LibraryID)
	if s.onCatalogueChange != nil {
		s.onCatalogueChange([]string{m.ID}, false)
	}
	return nil
}

func (s *ScraperService) findFillMatch(ctx context.Context, m *model.Media, lib *model.Library) *Match {
	if m.TMDbID > 0 || m.BangumiID > 0 || m.TheTVDBID != "" {
		return s.matchFromMediaExternalIDs(ctx, m, lib)
	}
	year := mediaYearHint(m)
	candidates := scrapeQueryCandidates(m, lib)
	for _, query := range candidates {
		var failure scrapeLookupFailure
		match := s.lookup(ctx, lib, m, query, year, false, &failure)
		if failure.ambiguous {
			break
		}
		if match != nil && metadataMatchTrusted(query, year, match) && automaticSourceNamesTrusted(candidates, match) {
			return match
		}
	}
	return nil
}

func missingEpisodeFields(m *model.Media, episode *TMDbEpisodeDetails, local *LocalMetadata, options ScrapeOptions) map[string]any {
	u := tmdbEpisodeMetadataUpdates(m, episode, m.Year, options)
	if strings.TrimSpace(m.EpisodeTitle) != "" {
		delete(u, "episode_title")
	}
	if m.EpisodeStillURL != "" {
		delete(u, "episode_still_url")
	}
	// Older scans copied the show plot/rating into every episode. Replace only
	// an exact inherited value, never a value supplied by the episode sidecar.
	if strings.TrimSpace(m.Overview) != "" && !(local != nil && local.InheritedOverview && m.Overview == local.Overview) {
		delete(u, "overview")
	}
	if m.Rating > 0 && !(local != nil && local.InheritedRating && m.RatingSource == "" && m.Rating == local.Rating) {
		delete(u, "rating")
		delete(u, "rating_source")
	}
	delete(u, "year") // episode air year must not split a series
	return u
}

func missingMovieFields(m *model.Media, match *Match) map[string]any {
	u := map[string]any{}
	fill := func(key, current, value string) {
		if strings.TrimSpace(current) == "" && strings.TrimSpace(value) != "" {
			u[key] = value
		}
	}
	fill("title", m.Title, match.Title)
	fill("original_name", m.OriginalName, match.OriginalName)
	fill("overview", m.Overview, match.Overview)
	fill("poster_url", m.PosterURL, match.PosterURL)
	fill("backdrop_url", m.BackdropURL, match.BackdropURL)
	fill("genres", m.Genres, strings.Join(match.Genres, ","))
	fill("countries", m.Countries, strings.Join(match.Countries, ","))
	fill("languages", m.Languages, strings.Join(match.Languages, ","))
	fill("release_date", m.ReleaseDate, match.ReleaseDate)
	if m.Year <= 0 && match.Year > 0 {
		u["year"] = match.Year
	}
	if m.Rating <= 0 && match.Rating > 0 {
		u["rating"] = match.Rating
		u["rating_source"] = match.ratingSource
	}
	if m.TMDbID <= 0 && match.TMDbID > 0 {
		u["tm_db_id"] = match.TMDbID
	}
	return u
}
