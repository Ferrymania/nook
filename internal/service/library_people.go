package service

import (
	"context"
	"strings"

	"github.com/Ferrymania/nook/internal/model"
	"github.com/Ferrymania/nook/internal/repository"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type LibraryPerson struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	ImageURL string `json:"image_url,omitempty"`
}

func (e *EmbyService) visiblePeopleMedia(ctx context.Context, visibility MediaVisibility) *gorm.DB {
	return e.repo.Media.FilteredQuery(ctx, repository.MediaQueryFilter{
		AllowedLibraryIDs:   visibility.AllowedLibraryIDs,
		ContentRatingPolicy: visibility.ContentRatingPolicy,
	}).Where("media.library_id IN (SELECT id FROM libraries WHERE enabled AND deleted_at IS NULL)")
}

func (e *EmbyService) SearchLibraryPeople(ctx context.Context, visibility MediaVisibility, term string, offset, limit int) ([]LibraryPerson, int64, error) {
	people := []LibraryPerson{}
	if term = strings.TrimSpace(term); term == "" {
		return people, 0, nil
	}
	db := e.repo.DB.WithContext(ctx)
	credits := indexedCredits(db, e.visiblePeopleMedia(ctx, visibility), EmbyCatalogueFilter{})
	order := clause.Expr{
		SQL: "CASE WHEN lower(name) = lower(?) THEN 0 ELSE 1 END, lower(name), id", Vars: []any{term},
	}
	rows, total, err := queryPeoplePage(db, credits, term, offset, limit, order)
	if err != nil {
		return nil, 0, err
	}
	for _, row := range rows {
		people = append(people, e.libraryPerson(row))
	}
	return people, total, nil
}

func (e *EmbyService) LibraryPersonWorks(ctx context.Context, visibility MediaVisibility, id string) (LibraryPerson, []model.Media, error) {
	if !embyIsPersonID(id) || len(id) > 128 {
		return LibraryPerson{}, nil, gorm.ErrRecordNotFound
	}
	db := e.repo.DB.WithContext(ctx)
	media := e.visiblePeopleMedia(ctx, visibility)
	credits := indexedCredits(db, media.Session(&gorm.Session{}), EmbyCatalogueFilter{PersonIDs: []string{id}})
	rows, _, err := queryPeoplePage(db, credits.Session(&gorm.Session{}), "", 0, 1, clause.Expr{SQL: "lower(name), id"})
	if err != nil {
		return LibraryPerson{}, nil, err
	}
	if len(rows) == 0 {
		return LibraryPerson{}, nil, gorm.ErrRecordNotFound
	}
	var works []model.Media
	keys := credits.Select("DISTINCT w.source_key")
	if err := media.Where(embyIndexedKeySQL+" IN (?)", keys).Order("media.id").Find(&works).Error; err != nil {
		return LibraryPerson{}, nil, err
	}
	return e.libraryPerson(rows[0]), GroupMediaSeriesItems(works), nil
}

func (e *EmbyService) libraryPerson(row catalogueCredit) LibraryPerson {
	return LibraryPerson{ID: row.ID, Name: row.Name, ImageURL: e.tmdb.ProfileImageURL(tmdbProfilePathFromTag(row.ImageTag))}
}
