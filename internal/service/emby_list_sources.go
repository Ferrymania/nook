package service

import (
	"context"
	"slices"
	"strings"

	"gorm.io/gorm"

	"github.com/Ferrymania/nook/internal/model"
	"github.com/Ferrymania/nook/internal/repository"
)

// Only list builders attach this snapshot. Detail and playback requests keep
// their independent lookups, including after a file or its probe has changed.
type embyListSources struct {
	versions map[string][]model.Media
	probes   map[string]*model.MediaProbe
}

type embyListSourcesKey struct{}

func listSourcesFromContext(ctx context.Context) *embyListSources {
	page, _ := ctx.Value(embyListSourcesKey{}).(*embyListSources)
	return page
}

func (e *EmbyService) withListSources(ctx context.Context, rows []model.Media, userID string) context.Context {
	if len(rows) == 0 || e == nil || e.repo == nil || e.repo.DB == nil {
		return ctx
	}
	if _, ok := ctx.Value(contentRatingContextKey{}).(model.ContentRatingPolicy); !ok {
		ctx = WithContentRatingPolicy(ctx, e.mediaVisibility(ctx, userID).ContentRatingPolicy)
	}
	page := &embyListSources{
		versions: make(map[string][]model.Media, len(rows)),
		probes:   make(map[string]*model.MediaProbe, len(rows)),
	}
	for batch := range slices.Chunk(rows, 500) {
		if err := e.loadListVersions(ctx, batch, page.versions); err != nil {
			// A batch failure must not turn multiple versions into a single source.
			return ctx
		}
	}
	if e.repo.MediaProbe != nil {
		ids := make([]string, 0, len(rows))
		for _, versions := range page.versions {
			for i := range versions {
				id := versions[i].ID
				if _, seen := page.probes[id]; !seen {
					ids = append(ids, id)
					page.probes[id] = nil // a known miss must not trigger another lookup
				}
			}
		}
		for batch := range slices.Chunk(ids, 1000) {
			probes, err := e.repo.MediaProbe.FindByMediaIDs(ctx, batch)
			if err != nil {
				page.probes = nil // fall back to individual reads
				break
			}
			for i := range probes {
				page.probes[probes[i].MediaID] = &probes[i]
			}
		}
	}
	return context.WithValue(ctx, embyListSourcesKey{}, page)
}

// Match the same candidates as mediaVersionSiblings, including versions that
// fall outside the requested page. Carry the requesting ID through the join:
// different cards can share a version key but have different primary sources.
func (e *EmbyService) loadListVersions(ctx context.Context, rows []model.Media, versions map[string][]model.Media) error {
	// Keep each matching column in an equality join. A CASE in the join would
	// compare every movie in a library with every card (all have season/episode 0).
	type lookup struct {
		condition string
		values    []string
		args      []any
	}
	tmdb := lookup{condition: "media.tm_db_id = wanted.provider_id"}
	bangumi := lookup{condition: "media.bangumi_id = wanted.provider_id"}
	title := lookup{condition: "LOWER(media.title) = wanted.title AND (wanted.year <= 0 OR media.year = wanted.year)"}
	for i := range rows {
		m := &rows[i]
		if _, seen := versions[m.ID]; seen {
			continue
		}
		versions[m.ID] = nil
		var group *lookup
		var providerID int
		var name string
		switch {
		case m.TMDbID > 0:
			group, providerID = &tmdb, m.TMDbID
		case m.BangumiID > 0:
			group, providerID = &bangumi, m.BangumiID
		default:
			name = mediaVersionTitle(m)
			if name == "" {
				continue
			}
			group = &title
		}
		group.values = append(group.values, "(?::text,?::text,?::bigint,?::bigint,?::float8,?::bigint,?::text,?::bigint)")
		group.args = append(group.args, m.ID, m.LibraryID, m.SeasonNum, m.EpisodeNum, m.EpisodeFraction, providerID, name, m.Year)
	}
	db := e.repo.DB.WithContext(ctx)
	var query *gorm.DB
	for _, group := range []*lookup{&tmdb, &bangumi, &title} {
		if len(group.values) == 0 {
			continue
		}
		join := `JOIN (VALUES ` + strings.Join(group.values, ",") + `) AS wanted(id, lib, season, episode, fraction, provider_id, title, year)
			ON media.library_id = wanted.lib AND media.season_num = wanted.season
			AND media.episode_num = wanted.episode AND media.episode_fraction = wanted.fraction
			AND ` + group.condition
		q := db.Model(&model.Media{}).Select("media.*, wanted.id AS requested_id").Joins(join, group.args...)
		q = repository.ApplyContentRatingPolicy(q, contentRatingPolicyFromContext(ctx))
		if query == nil {
			query = q
		} else {
			query = db.Table("(? UNION ALL ?) AS media", query, q)
		}
	}
	if query != nil {
		var matches []struct {
			model.Media
			RequestedID string
		}
		if err := query.Find(&matches).Error; err != nil {
			return err
		}
		for i := range matches {
			match := &matches[i]
			versions[match.RequestedID] = append(versions[match.RequestedID], match.Media)
		}
	}
	for i := range rows {
		m := &rows[i]
		versions[m.ID] = e.orderMediaVersions(m, versions[m.ID])
	}
	return nil
}
