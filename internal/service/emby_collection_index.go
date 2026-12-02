package service

import (
	"context"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/Ferrymania/nook/internal/model"
	"go.uber.org/zap"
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

// Fill the provider relationship for films matched before the feature was added.
func (e *EmbyService) indexMovieCollections(ctx context.Context) {
	if e.tmdb == nil {
		return
	}
	for ctx.Err() == nil {
		wait := time.Minute
		if key := e.tmdb.resolveAPIKey(ctx); key != "" {
			count, err := e.indexMovieCollectionBatch(ctx, key)
			if err != nil && ctx.Err() == nil {
				e.log.Warn("update movie collection index", zap.Error(err))
			}
			if count == 32 {
				wait = time.Second
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

func (e *EmbyService) indexMovieCollectionBatch(ctx context.Context, apiKey string) (int, error) {
	db := e.repo.DB.WithContext(ctx)
	q := e.collectionMovieQuery(ctx, "").
		Where("media.tm_db_id > 0").
		Joins("LEFT JOIN tm_db_movie_collections c ON c.movie_id=media.tm_db_id").
		Where("c.refresh_at IS NULL OR c.refresh_at <= ?", time.Now())
	var ids []int
	if err := q.Distinct("media.tm_db_id").Order("media.tm_db_id").Limit(32).Pluck("media.tm_db_id", &ids).Error; err != nil {
		return 0, err
	}
	for _, id := range ids {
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
			continue
		}
		// Keep known membership on transient failures and give the provider time to recover.
		entry := model.TMDbMovieCollection{MovieID: id, RefreshAt: checked.Add(time.Hour)}
		if err := db.Clauses(clause.OnConflict{
			Columns: []clause.Column{{Name: "movie_id"}}, DoUpdates: clause.AssignmentColumns([]string{"refresh_at"}),
			Where: clause.Where{Exprs: []clause.Expression{clause.Expr{SQL: "tm_db_movie_collections.checked_at <= EXCLUDED.checked_at"}}},
		}).Create(&entry).Error; err != nil {
			return 0, err
		}
	}
	return len(ids), nil
}
