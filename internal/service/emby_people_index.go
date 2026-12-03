package service

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/Ferrymania/nook/internal/model"
	"go.uber.org/zap"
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

func (e *EmbyService) saveWorkPeople(ctx context.Context, key string, people []map[string]any, refresh time.Duration, preserve bool) error {
	if people == nil {
		people = []map[string]any{}
	}
	snapshot := model.EmbyWorkPeople{SourceKey: key, People: people, RefreshAt: time.Now().Add(refresh)}
	update := []string{"people", "refresh_at"}
	if preserve {
		update = []string{"refresh_at"}
	}
	return e.repo.DB.WithContext(ctx).Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "source_key"}}, DoUpdates: clause.AssignmentColumns(update)}).Create(&snapshot).Error
}

// Index existing and newly scanned titles outside client requests. One work
// per lookup, paced even on cold start; a failed provider lookup is retried.
func (e *EmbyService) indexPeople(ctx context.Context) {
	for ctx.Err() == nil {
		wait := time.Minute
		count, err := e.indexPeopleBatch(ctx)
		if err != nil && ctx.Err() == nil {
			e.log.Warn("update credits index", zap.Error(err))
		} else if count == 32 {
			wait = time.Second
		}
		if !waitForPeopleIndex(ctx, wait) {
			return
		}
	}
}

// Schedule an NFO lookup for each file only after TMDB has no credits for
// that work. Successful TMDB credits are fetched once for all versions/episodes.
func (e *EmbyService) indexPeopleBatch(ctx context.Context) (int, error) {
	type candidate struct {
		model.Media
		SourceKey string
	}
	var batch []candidate
	q := e.repo.DB.WithContext(ctx).Model(&model.Media{}).
		Joins("LEFT JOIN emby_work_people provider ON provider.source_key = " + embyWorkKeySQL).
		Joins("CROSS JOIN LATERAL (SELECT CASE WHEN media.tm_db_id>0 AND provider.refresh_at>CURRENT_TIMESTAMP AND jsonb_array_length(provider.people)=0 THEN " + embyLocalPeopleKeySQL + " ELSE " + embyWorkKeySQL + " END AS key) job").
		Joins("LEFT JOIN emby_work_people snapshot ON snapshot.source_key=job.key").
		Where("snapshot.refresh_at IS NULL OR snapshot.refresh_at <= CURRENT_TIMESTAMP").
		Select("DISTINCT ON (job.key) job.key AS source_key, media.id, media.path, media.tm_db_id, media.season_num, media.episode_num").
		Order("job.key, media.id").Limit(32)
	if err := q.Find(&batch).Error; err != nil {
		return 0, err
	}
	for _, job := range batch {
		if !waitForPeopleIndex(ctx, 250*time.Millisecond) {
			return 0, ctx.Err()
		}
		var people []map[string]any
		var err error
		if job.SourceKey == localPeopleKey(&job.Media) {
			people = e.resolveNFOMediaPeople(&job.Media)
		} else {
			people, err = e.fetchTMDbPeople(ctx, &job.Media)
		}
		refresh := 7 * 24 * time.Hour
		if len(people) == 0 {
			refresh = 6 * time.Hour
		}
		if err != nil {
			refresh = time.Hour
		}
		if err := e.saveWorkPeople(ctx, job.SourceKey, people, refresh, err != nil); err != nil {
			return 0, err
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
