package service

import (
	"context"
	"strings"

	"github.com/Ferrymania/nook/internal/model"
	"github.com/Ferrymania/nook/internal/repository"
	"go.uber.org/zap"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type LibraryPerson struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	ImageURL string `json:"image_url,omitempty"`
	Role     string `json:"role,omitempty"`
}

// LibraryCast reads the same snapshot as person search, in billing order.
// A missing index must not trigger provider lookups on the detail request.
func (e *EmbyService) LibraryCast(ctx context.Context, visibility MediaVisibility, mediaID string) []LibraryPerson {
	key := e.visiblePeopleMedia(ctx, visibility).Where("media.id = ?", mediaID).Select(embyIndexedKeySQL)
	var snapshot model.EmbyWorkPeople
	if err := e.repo.DB.WithContext(ctx).Select("people").Where("source_key IN (?)", key).Find(&snapshot).Error; err != nil {
		e.log.Warn("read indexed cast", zap.String("media_id", mediaID), zap.Error(err))
		return nil
	}
	var cast []LibraryPerson
	for _, credit := range snapshot.People {
		if credit["Type"] != "Actor" {
			continue
		}
		id, _ := credit["Id"].(string)
		name, _ := credit["Name"].(string)
		if !embyIsPersonID(id) || strings.TrimSpace(name) == "" {
			continue
		}
		tag, _ := credit["PrimaryImageTag"].(string)
		person := e.libraryPerson(catalogueCredit{ID: id, Name: name, ImageTag: tag})
		if role, ok := credit["Role"].(string); ok && role != "Actor" {
			person.Role = strings.TrimSpace(role)
		}
		cast = append(cast, person)
	}
	return cast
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
