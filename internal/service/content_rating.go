package service

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"github.com/Ferrymania/nook/internal/model"
)

type tmdbCertificates struct {
	ReleaseDates struct {
		Success *bool `json:"success"`
		Results []struct {
			Country  string `json:"iso_3166_1"`
			Releases []struct {
				Certification string `json:"certification"`
			} `json:"release_dates"`
		} `json:"results"`
	} `json:"release_dates"`
	ContentRatings struct {
		Success *bool `json:"success"`
		Results []struct {
			Country string `json:"iso_3166_1"`
			Rating  string `json:"rating"`
		} `json:"results"`
	} `json:"content_ratings"`
}

func (c tmdbCertificates) failed() bool {
	return (c.ReleaseDates.Success != nil && !*c.ReleaseDates.Success) || (c.ContentRatings.Success != nil && !*c.ContentRatings.Success)
}

var unratedCertificates = []string{"", "NR", "UR", "UNRATED", "NOT RATED"}

func (c tmdbCertificates) rating(productionCountries []string) model.ContentRating {
	if c.failed() || (c.ReleaseDates.Results == nil && c.ContentRatings.Results == nil) {
		return model.ContentRating{}
	}
	var candidates []model.ContentRating
	consider := func(raw, country string) {
		if strings.TrimSpace(raw) != "" && strings.TrimSpace(country) != "" {
			candidates = append(candidates, model.NewContentRating(raw, country, "tmdb"))
		}
	}
	for _, row := range c.ReleaseDates.Results {
		for _, release := range row.Releases {
			consider(release.Certification, row.Country)
		}
	}
	for _, row := range c.ContentRatings.Results {
		consider(row.Rating, row.Country)
	}
	if len(candidates) == 0 {
		return model.NewContentRating("", "", "tmdb")
	}

	priority := func(r model.ContentRating) int {
		if slices.Contains(unratedCertificates, r.OfficialRating) {
			return 3
		}
		if r.RatingCountry == "US" && r.ContentRatingLevel > 0 {
			return 0
		}
		if slices.Contains(productionCountries, r.RatingCountry) {
			return 1
		}
		return 2
	}
	return slices.MinFunc(candidates, func(a, b model.ContentRating) int {
		return cmp.Or(cmp.Compare(priority(a), priority(b)),
			cmp.Compare(a.RatingCountry, b.RatingCountry),
			cmp.Compare(b.ContentRatingLevel, a.ContentRatingLevel),
			cmp.Compare(a.OfficialRating, b.OfficialRating))
	})
}

func contentRatingUpdates(r model.ContentRating) map[string]any {
	return map[string]any{"official_rating": r.OfficialRating, "rating_country": r.RatingCountry, "content_rating_level": r.ContentRatingLevel, "content_rating_source": r.ContentRatingSource, "content_rating_checked_at": r.ContentRatingCheckedAt}
}

func addContentRatingUpdates(updates map[string]any, r model.ContentRating) {
	for key, value := range contentRatingUpdates(r) {
		updates[key] = value
	}
}

// Persist the certificate collected by normal scraping. Every episode receives
// the show certificate; explicit NFO/manual ratings take precedence.
func (s *ScraperService) saveContentRating(ctx context.Context, m *model.Media, lib *model.Library, r model.ContentRating) error {
	if m == nil || r.ContentRatingCheckedAt == nil {
		return nil
	}
	q := s.repo.DB.WithContext(ctx).Model(&model.Media{}).Where("id = ?", m.ID)
	if r.ContentRatingSource != "manual" {
		q = q.Where("content_rating_source <> ?", "manual")
	}
	if r.ContentRatingSource == "tmdb" {
		q = q.Where("content_rating_source <> ?", "nfo")
	}
	if err := q.Updates(contentRatingUpdates(r)).Error; err != nil {
		return err
	}
	if mediaIsEpisodic(m, lib) && r.ContentRatingSource == "tmdb" {
		if err := s.repo.DB.WithContext(ctx).Model(&model.Series{}).Where("library_id = ? AND tm_db_id = ?", m.LibraryID, m.TMDbID).Where("content_rating_source NOT IN ?", []string{"manual", "nfo"}).Updates(contentRatingUpdates(r)).Error; err != nil {
			return err
		}
	}
	s.cache.invalidateLibraryMedia(m.LibraryID)
	if s.onSeriesMetadataChanged != nil {
		s.onSeriesMetadataChanged()
	}
	return nil
}

// Clear user-scoped visibility and payloads immediately after preferences save.
func (e *EmbyService) InvalidateUserVisibility(ctx context.Context, userID string) {
	if e == nil {
		return
	}
	e.visibilityMu.Lock()
	delete(e.visibilityCache, strings.TrimSpace(userID))
	e.visibilityRevision++
	e.visibilityMu.Unlock()
	e.invalidateSeriesMetadata()
	if e.cache != nil {
		e.cache.DeletePrefix(ctx, "media:emby:")
	}
}

type contentRatingContextKey struct{}

func WithContentRatingPolicy(ctx context.Context, p model.ContentRatingPolicy) context.Context {
	return context.WithValue(ctx, contentRatingContextKey{}, p)
}
func contentRatingPolicyFromContext(ctx context.Context) model.ContentRatingPolicy {
	p, _ := ctx.Value(contentRatingContextKey{}).(model.ContentRatingPolicy)
	return p
}
