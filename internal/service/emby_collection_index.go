package service

import (
	"context"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/Ferrymania/nook/internal/model"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type tmdbCollectionReference struct {
	ID           int    `json:"id"`
	Name         string `json:"name"`
	PosterPath   string `json:"poster_path"`
	BackdropPath string `json:"backdrop_path"`
}

func (t *TMDbProvider) movieCollection(ctx context.Context, movieID int, apiKey string) (tmdbCollectionReference, error) {
	query := url.Values{"api_key": {apiKey}, "language": {tmdbMetadataLanguage(ctx)}}
	var result struct {
		Collection tmdbCollectionReference `json:"belongs_to_collection"`
	}
	err := t.getJSON(ctx, t.resolveBaseURL(ctx)+"/movie/"+strconv.Itoa(movieID)+"?"+query.Encode(), &result)
	return result.Collection, err
}

func saveTMDbMovieCollection(ctx context.Context, db *gorm.DB, tmdb *TMDbProvider, movieID int, ref tmdbCollectionReference, checked time.Time) error {
	entry := model.TMDbMovieCollection{
		MovieID: movieID, CollectionID: ref.ID, Name: strings.TrimSpace(ref.Name),
		CheckedAt: checked, RefreshAt: checked.Add(30 * 24 * time.Hour),
	}
	if tmdbProfilePathRE.MatchString(ref.PosterPath) {
		entry.PosterURL = strings.TrimRight(tmdb.imgCDN, "/") + "/w500" + ref.PosterPath
	}
	if tmdbProfilePathRE.MatchString(ref.BackdropPath) {
		entry.BackdropURL = strings.TrimRight(tmdb.imgCDN, "/") + "/w1280" + ref.BackdropPath
	}
	return db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "movie_id"}},
		DoUpdates: clause.AssignmentColumns([]string{"collection_id", "name", "poster_url", "backdrop_url", "checked_at", "refresh_at"}),
		Where:     clause.Where{Exprs: []clause.Expression{clause.Expr{SQL: "tm_db_movie_collections.checked_at <= EXCLUDED.checked_at"}}},
	}).Create(&entry).Error
}

func (e *EmbyService) indexMovieCollectionPage(ctx context.Context, apiKey string, mediaIDs []string) (int, error) {
	db := e.repo.DB.WithContext(ctx)
	q := e.collectionMovieQuery(ctx, "").
		Where("media.tm_db_id > 0").
		Joins("LEFT JOIN tm_db_movie_collections c ON c.movie_id=media.tm_db_id").
		Where("c.refresh_at IS NULL OR c.refresh_at <= ?", time.Now())
	if mediaIDs != nil {
		q = q.Where("media.id IN ?", mediaIDs)
	}
	var movies []struct {
		MovieID int
		MediaID string
	}
	if err := q.Select("media.tm_db_id AS movie_id, MIN(media.id) AS media_id").Group("media.tm_db_id").Order("media.tm_db_id").Limit(catalogueIndexBatchSize).Scan(&movies).Error; err != nil {
		return 0, err
	}
	for _, movie := range movies {
		id := movie.MovieID
		select {
		case <-ctx.Done():
			return 0, ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
		checked := time.Now()
		ref, err := e.tmdb.movieCollection(ctx, id, apiKey)
		if err == nil {
			if err = saveTMDbMovieCollection(ctx, db, e.tmdb, id, ref, checked); err != nil {
				return 0, err
			}
			e.cache.DeletePrefix(ctx, embyCollectionCountPrefix)
			continue
		}
		// Keep known membership on transient failures and give the provider time to recover.
		if ctx.Err() != nil {
			return 0, ctx.Err()
		}
		e.catalogue.retry(movie.MediaID, false)
		entry := model.TMDbMovieCollection{MovieID: id, CheckedAt: checked, RefreshAt: checked.Add(time.Hour)}
		if err := db.Clauses(clause.OnConflict{
			Columns: []clause.Column{{Name: "movie_id"}}, DoUpdates: clause.AssignmentColumns([]string{"refresh_at"}),
			Where: clause.Where{Exprs: []clause.Expression{clause.Expr{SQL: "tm_db_movie_collections.checked_at <= EXCLUDED.checked_at"}}},
		}).Create(&entry).Error; err != nil {
			return 0, err
		}
	}
	return len(movies), nil
}
