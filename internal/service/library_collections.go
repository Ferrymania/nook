package service

import (
	"context"

	"github.com/Ferrymania/nook/internal/model"
	"github.com/Ferrymania/nook/internal/repository"
	"gorm.io/gorm"
)

type LibraryMovieCollection struct {
	MovieCollectionSummary
	Items []MediaItem `json:"items"`
}

func (e *EmbyService) libraryCollectionMovies(ctx context.Context, libraryID string, visibility MediaVisibility) (*gorm.DB, error) {
	if !LibraryIDAllowed(visibility, libraryID) {
		return nil, gorm.ErrRecordNotFound
	}
	var library model.Library
	err := e.repo.DB.WithContext(ctx).Where("id = ? AND enabled AND type = 'movie'", libraryID).First(&library).Error
	if err != nil {
		return nil, err
	}
	query := e.repo.Media.FilteredQuery(ctx, repository.MediaQueryFilter{
		LibraryID: libraryID, ContentRatingPolicy: visibility.ContentRatingPolicy,
	})
	return query.Where("COALESCE(media.series_id, '') = '' AND COALESCE(media.season_num, 0) = 0 AND COALESCE(media.episode_num, 0) = 0"), nil
}

func (e *EmbyService) ListLibraryMovieCollections(ctx context.Context, libraryID, mediaID string, visibility MediaVisibility, filters MediaListFilters) ([]MovieCollectionSummary, error) {
	movies, err := e.libraryCollectionMovies(ctx, libraryID, visibility)
	if err != nil {
		return nil, err
	}
	var matching *gorm.DB
	if !filters.empty() || mediaID != "" {
		filtered := e.repo.Media.FilteredQuery(ctx, filters.apply(repository.MediaQueryFilter{LibraryID: libraryID}))
		matching = movies.Session(&gorm.Session{}).Where("media.id IN (?)", filtered.Select("media.id"))
		if mediaID != "" {
			movie := movies.Session(&gorm.Session{}).Where("media.id = ?", mediaID).Select(collectionMovieKeySQL)
			matching = matching.Where(collectionMovieKeySQL+" IN (?)", movie)
		}
	}
	return e.libraryCollectionSummaries(ctx, movies, matching, "")
}

func (e *EmbyService) libraryCollectionSummaries(ctx context.Context, movies, matching *gorm.DB, collectionID string) ([]MovieCollectionSummary, error) {
	db := e.repo.DB.WithContext(ctx)
	collections := movieCollectionSummaryQuery(db, movies.Session(&gorm.Session{}), matching, false)
	if collectionID != "" {
		collections = collections.Where("collections.id = ?", collectionID)
	}
	rows := []MovieCollectionSummary{}
	err := collections.Select("collections.id, collections.name, collections.child_count, collections.automatic, COALESCE(NULLIF(collections.poster_url, ''), cover.poster_url, '') AS poster_url").
		Joins("LEFT JOIN media AS cover ON cover.id = collections.cover_item_id AND cover.deleted_at IS NULL").
		Order("lower(collections.name), collections.id").Scan(&rows).Error
	return rows, err
}

func (e *EmbyService) GetLibraryMovieCollection(ctx context.Context, libraryID, collectionID string, visibility MediaVisibility) (*LibraryMovieCollection, error) {
	movies, err := e.libraryCollectionMovies(ctx, libraryID, visibility)
	if err != nil {
		return nil, err
	}
	collections, err := e.libraryCollectionSummaries(ctx, movies, nil, collectionID)
	if err != nil {
		return nil, err
	}
	if len(collections) == 0 {
		return nil, gorm.ErrRecordNotFound
	}
	var rows []model.Media
	if err := withCollectionMembers(movies, collectionID).Find(&rows).Error; err != nil {
		return nil, err
	}
	items := []MediaItem{}
	if len(rows) > 0 {
		items = SortMediaItems(groupMediaVersionsByKey(rows, collectionMovieKey), "release_date", "asc", nil)
	}
	collection := collections[0]
	collection.ChildCount = len(items)
	return &LibraryMovieCollection{MovieCollectionSummary: collection, Items: items}, nil
}

func (e *EmbyService) CreateLibraryMovieCollection(ctx context.Context, userID, libraryID, name string, ids []string, visibility MediaVisibility) error {
	movies, err := e.libraryCollectionMovies(ctx, libraryID, visibility)
	if err != nil {
		return err
	}
	if len(deduplicateNonEmpty(ids)) == 0 {
		return ErrCollectionInvalid
	}
	_, err = e.createCollection(ctx, userID, name, ids, movies)
	return err
}

func (e *EmbyService) AddLibraryMovieCollectionItems(ctx context.Context, userID, libraryID, collectionID string, ids []string, visibility MediaVisibility) error {
	movies, err := e.libraryCollectionMovies(ctx, libraryID, visibility)
	if err != nil {
		return err
	}
	ids, err = cleanCollectionIDs(ids)
	if err != nil || len(ids) == 0 {
		return ErrCollectionInvalid
	}
	return e.withManualCollection(ctx, userID, collectionID, func(tx *gorm.DB, collection *model.MovieCollection) error {
		member := withCollectionMembers(movies.Session(&gorm.Session{}), collectionID).Select("1").Limit(1)
		var found int64
		if err := tx.Table("(?) AS member", member).Count(&found).Error; err != nil {
			return err
		}
		if found == 0 {
			return gorm.ErrRecordNotFound
		}
		return editCollectionMembers(tx, movies, collection.ID, ids, false)
	})
}
