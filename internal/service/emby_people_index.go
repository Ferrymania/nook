package service

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/Ferrymania/nook/internal/model"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Keep this expression in sync with embyMediaPeopleCacheKey. A show's
// aggregate credits are shared across episodes; movie and TV TMDB IDs overlap.
const embyWorkKeySQL = `(CASE WHEN media.tm_db_id > 0 THEN 'tmdb:' || media.tm_db_id || CASE WHEN media.season_num > 0 OR media.episode_num > 0 THEN ':tv' ELSE ':movie' END ELSE 'media:' || media.id END)`

// NFO cast is file-specific. Include the provider binding so rematching a file
// cannot expose the previous title's locally supplied credits.
const embyLocalPeopleKeySQL = `('media:' || media.id || CASE WHEN media.tm_db_id > 0 THEN ':' || media.tm_db_id ELSE '' END)`
const embyIndexedKeySQL = `(CASE WHEN media.tm_db_id > 0 AND EXISTS (SELECT 1 FROM emby_work_people source WHERE source.source_key = ` + embyWorkKeySQL + ` AND jsonb_array_length(source.people)>0) THEN ` + embyWorkKeySQL + ` ELSE ` + embyLocalPeopleKeySQL + ` END)`

func localPeopleKey(m *model.Media) string {
	if m.TMDbID > 0 {
		return "media:" + m.ID + ":" + strconv.Itoa(m.TMDbID)
	}
	return embyMediaPeopleCacheKey(m)
}

func (e *EmbyService) saveWorkPeople(ctx context.Context, snapshot model.EmbyWorkPeople, preserve bool) error {
	if snapshot.People == nil {
		snapshot.People = []map[string]any{}
	}
	update := []string{"refresh_at", "checked_at"}
	if preserve {
		// A failed lookup did not cover the new season. The daily sweep must
		// still be able to discover it if the process loses its in-memory retry.
		snapshot.IndexedSeasons = nil
	} else {
		update = append(update, "people", "indexed_seasons")
	}
	return e.repo.DB.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "source_key"}},
		DoUpdates: clause.AssignmentColumns(update),
		Where:     clause.Where{Exprs: []clause.Expression{clause.Expr{SQL: "emby_work_people.checked_at IS NULL OR emby_work_people.checked_at <= EXCLUDED.checked_at"}}},
	}).Create(&snapshot).Error
}

func (e *EmbyService) creditSeasons(ctx context.Context, m *model.Media) ([]int, error) {
	if m.TMDbID <= 0 || (m.SeasonNum == 0 && m.EpisodeNum == 0) {
		return nil, nil
	}
	var seasons []int
	err := e.repo.DB.WithContext(ctx).Model(&model.Media{}).Where("tm_db_id = ? AND (season_num > 0 OR episode_num > 0)", m.TMDbID).Distinct("season_num").Order("season_num").Pluck("season_num", &seasons).Error
	return seasons, err
}

func (e *EmbyService) indexPeoplePage(ctx context.Context, scope catalogueIndexScope, localOnly bool) (int, error) {
	type candidate struct {
		model.Media
		SourceKey string
	}
	var batch []candidate
	key := embyWorkKeySQL
	providerEnabled := e.tmdb != nil && e.tmdb.resolveAPIKey(ctx) != ""
	missingSeason := "FALSE"
	if providerEnabled {
		missingSeason = "(media.tm_db_id > 0 AND (media.season_num > 0 OR media.episode_num > 0) AND (provider.checked_at IS NULL OR provider.refresh_at <= CURRENT_TIMESTAMP) AND NOT COALESCE(provider.indexed_seasons, '[]'::jsonb) @> jsonb_build_array(media.season_num))"
	}
	q := e.repo.DB.WithContext(ctx).Model(&model.Media{}).
		Joins("LEFT JOIN emby_work_people provider ON provider.source_key = " + embyWorkKeySQL)
	switch {
	case localOnly:
		key = embyLocalPeopleKeySQL
		q = q.Where("media.tm_db_id > 0 AND jsonb_array_length(provider.people) = 0")
	case len(scope.forcedAt) == 0:
		key = "(CASE WHEN media.tm_db_id > 0 AND provider.refresh_at > CURRENT_TIMESTAMP AND jsonb_array_length(provider.people)=0 AND NOT " + missingSeason + " THEN " + embyLocalPeopleKeySQL + " ELSE " + embyWorkKeySQL + " END)"
	}
	q = q.Joins("CROSS JOIN LATERAL (SELECT " + key + " AS key) job").
		Joins("LEFT JOIN emby_work_people snapshot ON snapshot.source_key=job.key")
	if scope.ids != nil {
		q = q.Where("media.id IN ?", scope.ids)
	}
	if len(scope.forcedAt) == 0 {
		q = q.Where(`snapshot.source_key IS NULL OR
            (jsonb_array_length(snapshot.people)=0 AND snapshot.refresh_at <= CURRENT_TIMESTAMP) OR
            (job.key = ` + embyWorkKeySQL + ` AND ` + missingSeason + `)`)
	} else {
		// Other editions or episodes may have completed the same queued lookup.
		requested := e.repo.DB.WithContext(ctx).Where("snapshot.checked_at IS NULL")
		for _, id := range scope.ids {
			requested = requested.Or("media.id = ? AND snapshot.checked_at <= ?", id, scope.forcedAt[id])
		}
		q = q.Where(requested)
	}
	err := q.Select("DISTINCT ON (job.key) job.key AS source_key, media.id, media.path, media.tm_db_id, media.season_num, media.episode_num").
		Order("job.key, media.id").Limit(catalogueIndexBatchSize).Find(&batch).Error
	if err != nil {
		return 0, err
	}
	for _, job := range batch {
		if !waitForPeopleIndex(ctx, 250*time.Millisecond) {
			return 0, ctx.Err()
		}
		checked := time.Now()
		var people []map[string]any
		var seasons []int
		var lookupErr error
		preserve := false
		if job.SourceKey == localPeopleKey(&job.Media) {
			people = e.resolveNFOMediaPeople(&job.Media)
		} else if providerEnabled {
			seasons, err = e.creditSeasons(ctx, &job.Media)
			if err != nil {
				return 0, err
			}
			people, lookupErr = e.fetchTMDbPeople(ctx, &job.Media)
		} else {
			// Keep the last successful cast and its season coverage until TMDB is available.
			preserve = true
		}
		var refresh time.Duration
		if len(people) == 0 {
			refresh = 6 * time.Hour
		}
		if lookupErr != nil {
			if ctx.Err() != nil {
				return 0, ctx.Err()
			}
			refresh = time.Hour
			e.catalogue.retry(job.ID, true)
		}
		snapshot := model.EmbyWorkPeople{SourceKey: job.SourceKey, People: people, IndexedSeasons: seasons, CheckedAt: checked, RefreshAt: checked.Add(refresh)}
		if err := e.saveWorkPeople(ctx, snapshot, preserve || lookupErr != nil); err != nil {
			return 0, err
		}
		if lookupErr == nil {
			e.peopleMu.Lock()
			delete(e.peopleCache, job.SourceKey)
			e.peopleMu.Unlock()
		}
	}
	return len(batch), nil
}

func waitForPeopleIndex(ctx context.Context, d time.Duration) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(d):
		return true
	}
}

type catalogueCredit struct{ SourceKey, ID, Name, PersonType, Role, ImageTag string }

func (e *EmbyService) creditQuery(ctx context.Context, p ItemsParams) *gorm.DB {
	// Distinct work keys keep episodes and versions from multiplying the cast.
	media := p.applyRating(e.catalogueMedia(ctx, p))
	return indexedCredits(e.repo.DB.WithContext(ctx), media, p.EmbyCatalogueFilter)
}

func indexedCredits(db, media *gorm.DB, filter EmbyCatalogueFilter) *gorm.DB {
	media = media.Select("DISTINCT " + embyIndexedKeySQL)
	q := db.Table("emby_work_people AS w").
		Joins("CROSS JOIN LATERAL jsonb_array_elements(w.people) AS credit").
		Where("w.source_key IN (?)", media)
	return filterCreditQuery(q, filter)
}
func (e *EmbyService) catalogueCredits(ctx context.Context, p ItemsParams) ([]catalogueCredit, error) {
	q := e.creditQuery(ctx, p)
	var rows []catalogueCredit
	err := q.Select("w.source_key, credit->>'Id' AS id, credit->>'Name' AS name, credit->>'Type' AS person_type, credit->>'Role' AS role, credit->>'PrimaryImageTag' AS image_tag").Order("w.source_key, id, person_type").Scan(&rows).Error
	return rows, err
}
func filterCreditQuery(q *gorm.DB, f EmbyCatalogueFilter) *gorm.DB {
	if f.Person != "" {
		q = q.Where("LOWER(credit->>'Name') = LOWER(?)", f.Person)
	}
	if len(f.PersonIDs) > 0 {
		q = q.Where("credit->>'Id' IN ?", f.PersonIDs)
	}
	if len(f.PersonTypes) > 0 {
		q = q.Where("LOWER(credit->>'Type') IN ?", lowerPersonTypes(f.PersonTypes))
	}
	return q
}
func lowerPersonTypes(types []string) []string {
	out := make([]string, 0, len(types))
	for _, t := range types {
		out = append(out, strings.ToLower(t))
	}
	return out
}
