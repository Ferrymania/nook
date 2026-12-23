package service

import (
	"context"
	"strings"

	"github.com/Ferrymania/nook/internal/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func (e *EmbyService) CreateCollection(ctx context.Context, userID, name string, ids []string) (map[string]any, error) {
	return e.createCollection(ctx, userID, name, ids, nil)
}

func (e *EmbyService) createCollection(ctx context.Context, userID, name string, ids []string, movies *gorm.DB) (map[string]any, error) {
	if !e.playlistAdmin(ctx, userID) {
		return nil, ErrCollectionForbidden
	}
	name, err := collectionName(name)
	if err != nil {
		return nil, err
	}
	ids, err = cleanCollectionIDs(ids)
	if err != nil {
		return nil, err
	}
	collection := model.MovieCollection{Name: name}
	if len(ids) > 0 && movies == nil {
		movies = e.collectionMovieQuery(ctx, userID)
	}
	err = e.repo.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&collection).Error; err != nil {
			return err
		}
		if len(ids) == 0 {
			return nil
		}
		return editCollectionMembers(tx, movies, collection.ID, ids, false)
	})
	if err != nil {
		return nil, err
	}
	e.cache.DeletePrefix(ctx, embyCollectionCountPrefix)
	return map[string]any{"Id": embyManualCollectionPrefix + collection.ID, "Name": collection.Name}, nil
}

func (e *EmbyService) ChangeCollectionMembers(ctx context.Context, userID, id string, ids []string, remove bool) error {
	ids, err := cleanCollectionIDs(ids)
	if err != nil {
		return err
	}
	if len(ids) == 0 {
		return ErrCollectionInvalid
	}
	return e.withManualCollection(ctx, userID, id, func(tx *gorm.DB, collection *model.MovieCollection) error {
		return editCollectionMembers(tx, e.collectionMovieQuery(ctx, userID), collection.ID, ids, remove)
	})
}

func editCollectionMembers(tx, movies *gorm.DB, id string, ids []string, remove bool) error {
	var rows []model.Media
	// Resolve and validate all requested IDs before changing membership.
	// Use the same visibility as reads, including the caller's content limits.
	visible := movies.Where("media.id IN ?", ids).Select("media.id, media.tm_db_id")
	if err := tx.Table("(?) AS movies", visible).Scan(&rows).Error; err != nil {
		return err
	}
	if len(rows) != len(ids) {
		return gorm.ErrRecordNotFound
	}
	entries := make([]model.MovieCollectionMember, 0, len(rows))
	keys := make([]string, 0, len(rows))
	seen := map[string]bool{}
	for _, row := range rows {
		key := collectionMovieKey(row)
		if seen[key] {
			continue
		}
		seen[key] = true
		keys = append(keys, key)
		entries = append(entries, model.MovieCollectionMember{CollectionID: id, MovieKey: key, MediaID: row.ID})
	}
	if remove {
		return tx.Exec("DELETE FROM movie_collection_members AS m WHERE m.collection_id = ? AND "+collectionMemberKeySQL+" IN ?", id, keys).Error
	}
	return tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&entries).Error
}

func (e *EmbyService) RenameCollection(ctx context.Context, userID, id, name string) error {
	name, err := collectionName(name)
	if err != nil {
		return err
	}
	return e.withManualCollection(ctx, userID, id, func(tx *gorm.DB, collection *model.MovieCollection) error {
		return tx.Model(collection).Update("name", name).Error
	})
}

func (e *EmbyService) DeleteCollection(ctx context.Context, userID, id string) error {
	return e.withManualCollection(ctx, userID, id, func(tx *gorm.DB, collection *model.MovieCollection) error {
		if err := tx.Where("collection_id = ?", collection.ID).Delete(&model.MovieCollectionMember{}).Error; err != nil {
			return err
		}
		return tx.Delete(collection).Error
	})
}

func (e *EmbyService) withManualCollection(ctx context.Context, userID, id string, fn func(*gorm.DB, *model.MovieCollection) error) error {
	if !e.playlistAdmin(ctx, userID) || strings.HasPrefix(id, embyTMDbCollectionPrefix) {
		return ErrCollectionForbidden
	}
	native, ok := strings.CutPrefix(id, embyManualCollectionPrefix)
	if !ok || native == "" || len(native) > 36 {
		return gorm.ErrRecordNotFound
	}
	err := e.repo.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var collection model.MovieCollection
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", native).First(&collection).Error; err != nil {
			return err
		}
		return fn(tx, &collection)
	})
	if err == nil {
		e.cache.DeletePrefix(ctx, embyCollectionCountPrefix)
	}
	return err
}
