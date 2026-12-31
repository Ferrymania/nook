package service

import (
	"context"
	"maps"
	"slices"
	"strings"

	"gorm.io/gorm"

	"github.com/Ferrymania/nook/internal/model"
)

const mixedMovieColumns = `media.id, media.library_id, media.title, media.original_name, media.path,
	media.tm_db_id, media.bangumi_id, media.year, media.season_num, media.episode_num, media.episode_fraction,
	media.width, media.size_bytes, media.created_at, media.release_date, media.rating,
	CASE WHEN media.strm_url ~ '[^[:space:]]' THEN '1' ELSE '' END AS strm_url`

const mixedSeriesColumns = `media.id, media.library_id, media.series_id, media.title, media.original_name,
	media.scrape_status, media.path, media.created_at, media.updated_at, media.release_date, media.year, media.rating`

const mixedEpisodeColumns = mixedSeriesColumns + `, media.season_num, media.episode_num, media.episode_fraction, media.official_rating,
	media.tm_db_id, media.bangumi_id, media.thetvdb_id, media.douban_id`

// Rank only the original, capped set. Unlinked episodes still need Go's
// path-based identity rules, so they are never collapsed by this query.
func mixedSeriesRepresentatives(db, episodes *gorm.DB, sortKey string) *gorm.DB {
	// Keep the first row in release order for stable ties. An explicit
	// link and a title-derived link can share a storage ID, so include
	// the library and title when reducing linked episodes in SQL.
	key := "media.library_id, media.series_id, media.title"
	extra := ""
	switch sortKey {
	case "communityrating":
		key += ", (media.rating > 0)"
	case "name", "sortname":
		// The first episode already determines the display name.
	case "datecreated":
		extra = "media.created_at ASC"
	case "datelastcontentadded", "datelastmediaadded":
		extra = "media.created_at DESC NULLS LAST"
	default:
		// Release dates and fallback years are normalized by groupSeriesRows.
		key += ", media.release_date, media.year"
		extra = "media.created_at ASC"
	}
	columns := mixedSeriesColumns + ", ROW_NUMBER() OVER (PARTITION BY " + key + " ORDER BY " + mediaReleaseOrderSQL(true) + ") AS first_row"
	keep := "series_id IS NULL OR series_id !~ '[^[:space:]]' OR first_row = 1"
	if extra != "" {
		columns += ", ROW_NUMBER() OVER (PARTITION BY " + key + " ORDER BY " + extra + ") AS date_row"
		keep += " OR date_row = 1"
	}
	candidates := episodes.Select(mixedSeriesColumns)
	ranked := db.Table("(?) AS media", candidates).Select(columns)
	return db.Table("(?) AS media", ranked).Select(mixedSeriesColumns).
		Where(keep).Order(mediaReleaseOrderSQL(true))
}

func (e *EmbyService) mixedSeriesCandidates(ctx context.Context, episodes *gorm.DB, p ItemsParams, sortKey string) ([]embySeriesGroup, error) {
	var rows []model.Media
	if p.catalogueFiltered() || p.AnyProviderIDEquals != "" {
		// A matching actor or the first rated episode may be on any season.
		if err := episodes.Select(mixedEpisodeColumns).Find(&rows).Error; err != nil {
			return nil, err
		}
	} else {
		representatives := mixedSeriesRepresentatives(e.repo.DB.WithContext(ctx), episodes, sortKey)
		if err := representatives.Scan(&rows).Error; err != nil {
			return nil, err
		}
	}
	if len(rows) == 0 {
		return nil, nil
	}
	// Resolve titles and sort/filter overrides in one batch, including
	// negative lookups for orphaned links. Leave full synopses for the page.
	var ids []string
	seen := make(map[string]bool)
	for i := range rows {
		id := rows[i].SeriesID
		if strings.TrimSpace(id) == "" {
			id = e.seriesIDForMedia(ctx, &rows[i])
		}
		id = seriesMetadataStorageID(id)
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	var summaries []model.Series
	err := e.repo.DB.WithContext(ctx).Where("id IN ?", ids).
		Select("id, title, poster_url, backdrop_url, year, rating, official_rating, content_rating_level, tm_db_id, bangumi_id, thetvdb_id, douban_id").
		Find(&summaries).Error
	if err != nil {
		return nil, err
	}
	metadata := make(map[string]model.Series, len(summaries))
	for _, row := range summaries {
		metadata[row.ID] = row
	}
	if cache, ok := ctx.Value(embyPayloadCacheKey{}).(*embyPayloadCache); ok {
		for _, id := range ids {
			row, found := metadata[id]
			cache.setSeriesEntry(id, embyPayloadSeriesEntry{
				title: row.Title, posterURL: row.PosterURL, backdropURL: row.BackdropURL, found: found,
			})
		}
	}
	groups := e.groupSeriesRows(ctx, rows)
	applySeriesMetadata(groups, metadata)
	return groups, nil
}

func (e *EmbyService) mixedSeriesPage(ctx context.Context, episodes *gorm.DB, groups []embySeriesGroup) ([]embySeriesGroup, error) {
	var unlinked []string
	links := map[string]bool{}
	for _, group := range groups {
		for i := range group.Episodes {
			m := &group.Episodes[i]
			if strings.TrimSpace(m.SeriesID) == "" {
				unlinked = append(unlinked, m.ID)
			} else {
				links[m.SeriesID] = true
			}
		}
	}
	linked := slices.Collect(maps.Keys(links))
	// Apply the page restriction after the original visibility, search and
	// grouping limit, so a partially visible show never gains extra episodes.
	db := e.repo.DB.WithContext(ctx)
	ids := db.Table("(?) AS visible", episodes.Select("media.id, media.series_id")).
		Select("visible.id").Where("visible.series_id IN ? OR visible.id IN ?", linked, unlinked)
	var rows []model.Media
	err := db.Where("media.id IN (?)", ids).
		Select(mixedEpisodeColumns + ", media.poster_url, media.backdrop_url, media.episode_still_url, media.overview, media.genres").
		Order(mediaReleaseOrderSQL(true)).Find(&rows).Error
	if err != nil {
		return nil, err
	}
	return e.seriesGroupsFromMedia(ctx, rows), nil
}
