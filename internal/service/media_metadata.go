package service

import (
	"context"
	"errors"
	"strings"

	"github.com/Ferrymania/nook/internal/model"
	"gorm.io/gorm"
)

type MediaMetadataUpdate struct {
	OfficialRating *string  `json:"official_rating"`
	RatingCountry  *string  `json:"rating_country"`
	Title          *string  `json:"title"`
	OriginalName   *string  `json:"original_name"`
	Overview       *string  `json:"overview"`
	PosterURL      *string  `json:"poster_url"`
	BackdropURL    *string  `json:"backdrop_url"`
	Year           *int     `json:"year"`
	ReleaseDate    *string  `json:"release_date"`
	Rating         *float32 `json:"rating"`
	SeasonNum      *int     `json:"season_num"`
	EpisodeNum     *int     `json:"episode_num"`
	// EpisodeFraction 是集号的小数部分（11.5 的 0.5）。单独提供是为了让编辑
	// 「集」时不会把半集写成整数集号，也不会把整集写成小数。
	EpisodeFraction *float64 `json:"episode_fraction"`
	TMDbID          *int     `json:"tmdb_id"`
	BangumiID       *int     `json:"bangumi_id"`
	DoubanID        *string  `json:"douban_id"`
	TheTVDBID       *string  `json:"thetvdb_id"`
	Languages       *string  `json:"languages"`
	Countries       *string  `json:"countries"`
	Genres          *string  `json:"genres"`
}

func (s *MediaService) UpdateMetadata(ctx context.Context, id string, req MediaMetadataUpdate) (*model.Media, error) {
	if s == nil || s.repo == nil || s.repo.DB == nil {
		return nil, errors.New("media service unavailable")
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, errors.New("media id required")
	}
	existing, err := s.repo.Media.FindByID(ctx, id)
	if err != nil {
		return nil, err
	} else if existing == nil {
		return nil, errors.New("media not found")
	}
	updates := map[string]any{"scrape_status": "matched"}
	if req.OfficialRating != nil || req.RatingCountry != nil {
		raw, country := existing.OfficialRating, existing.RatingCountry
		if req.OfficialRating != nil {
			raw = *req.OfficialRating
		}
		if req.RatingCountry != nil {
			country = *req.RatingCountry
		}
		if len(raw) > 64 || len(country) > 8 {
			return nil, errors.New("content rating is too long")
		}
		addContentRatingUpdates(updates, model.NewContentRating(raw, country, "manual"))
	}
	if req.Title != nil {
		title := strings.TrimSpace(*req.Title)
		if title == "" {
			return nil, errors.New("title required")
		}
		updates["title"] = title
	}
	if req.OriginalName != nil {
		updates["original_name"] = strings.TrimSpace(*req.OriginalName)
	}
	if req.Overview != nil {
		updates["overview"] = strings.TrimSpace(*req.Overview)
	}
	if req.PosterURL != nil {
		updates["poster_url"] = strings.TrimSpace(*req.PosterURL)
	}
	if req.BackdropURL != nil {
		updates["backdrop_url"] = strings.TrimSpace(*req.BackdropURL)
	}
	if req.Year != nil {
		updates["year"] = clampNonNegativeInt(*req.Year)
	}
	if req.ReleaseDate != nil {
		updates["release_date"] = normalizeReleaseDate(*req.ReleaseDate)
	}
	if req.Rating != nil {
		rating := clampRating(*req.Rating)
		updates["rating"] = rating
		updates["rating_source"] = gorm.Expr("CASE WHEN rating = ? THEN rating_source ELSE '' END", rating)
	}
	if req.SeasonNum != nil {
		existing.SeasonNum = clampNonNegativeInt(*req.SeasonNum)
		updates["season_num"] = existing.SeasonNum
	}
	if req.EpisodeNum != nil {
		existing.EpisodeNum = clampNonNegativeInt(*req.EpisodeNum)
		updates["episode_num"] = existing.EpisodeNum
	}
	if !mediaIsEpisode(existing) && hasDerivedSeriesLink(existing) {
		updates["series_id"] = ""
	}
	if req.EpisodeFraction != nil {
		updates["episode_fraction"] = clampEpisodeFraction(*req.EpisodeFraction)
	}
	if req.TMDbID != nil {
		id := clampNonNegativeInt(*req.TMDbID)
		updates["tm_db_id"] = id
		if id != existing.TMDbID {
			updates["rating_source"] = ""
			if existing.ContentRatingSource != "manual" && req.OfficialRating == nil && req.RatingCountry == nil {
				addContentRatingUpdates(updates, model.ContentRating{})
			}
		}
	}
	if req.BangumiID != nil {
		updates["bangumi_id"] = clampNonNegativeInt(*req.BangumiID)
	}
	if req.DoubanID != nil {
		updates["douban_id"] = strings.TrimSpace(*req.DoubanID)
	}
	if req.TheTVDBID != nil {
		updates["thetvdb_id"] = strings.TrimSpace(*req.TheTVDBID)
	}
	if req.Languages != nil {
		updates["languages"] = normalizeMetadataCSV(*req.Languages)
	}
	if req.Countries != nil {
		updates["countries"] = normalizeMetadataCSV(*req.Countries)
	}
	if req.Genres != nil {
		updates["genres"] = normalizeMetadataCSV(*req.Genres)
	}

	if err := s.repo.DB.WithContext(ctx).Model(&model.Media{}).Where("id = ?", id).Updates(updates).Error; err != nil {
		return nil, err
	}
	defer s.cache.invalidateLibraryMedia(existing.LibraryID)
	if mediaIsEpisode(existing) && (req.Title != nil || req.SeasonNum != nil || req.EpisodeNum != nil) {
		if err := linkLocalSeries(ctx, s.repo, []string{id}); err != nil {
			return nil, err
		}
	}
	return s.repo.Media.FindByID(ctx, id)
}

func normalizeMetadataCSV(value string) string {
	parts := strings.FieldsFunc(value, func(r rune) bool {
		switch r {
		case ',', '，', ';', '；', '\n', '\r', '\t':
			return true
		default:
			return false
		}
	})
	out := make([]string, 0, len(parts))
	seen := map[string]struct{}{}
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		key := strings.ToLower(part)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, part)
	}
	return strings.Join(out, ",")
}

func clampNonNegativeInt(value int) int {
	if value < 0 {
		return 0
	}
	return value
}

// clampEpisodeFraction 把集号小数部分夹到 [0,1)：小于 0 或大于等于 1 都视为
// 「没有小数」，避免把非法值写进库。
func clampEpisodeFraction(value float64) float64 {
	if value <= 0 || value >= 1 {
		return 0
	}
	return value
}

func clampRating(value float32) float32 {
	if value < 0 {
		return 0
	}
	if value > 10 {
		return 10
	}
	return value
}
