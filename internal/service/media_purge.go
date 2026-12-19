package service

import (
	"cmp"
	"context"
	"maps"
	"slices"

	"github.com/Ferrymania/nook/internal/model"
	"github.com/Ferrymania/nook/internal/repository"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Only permanent removals use this transaction. Rename tombstones still own
// their caches and user links until they are adopted or expire.
type mediaPurge struct {
	tx           *gorm.DB
	removed      int64
	queueChanged bool
}

func withMediaPurge(ctx context.Context, repo *repository.Container, fn func(*mediaPurge) error) (int64, error) {
	var p mediaPurge
	err := repo.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		p.tx = tx
		return fn(&p)
	})
	if err != nil {
		return 0, err
	}
	if p.queueChanged {
		repo.ScrapeTask.NotifyChange()
	}
	return p.removed, nil
}

func purgeMedia(ctx context.Context, repo *repository.Container, filter string, args ...any) (int64, error) {
	return withMediaPurge(ctx, repo, func(p *mediaPurge) error { return p.remove(filter, args...) })
}

const purgeBatchSize = 500

// Lock the exact rows before removing dependents. A late probe or segment
// lookup must take a shared row lock before writing its cache.
func (p *mediaPurge) remove(filter string, args ...any) error {
	var ids []string
	if err := p.tx.Unscoped().Model(&model.Media{}).Where(filter, args...).Order("id").
		Clauses(clause.Locking{Strength: "UPDATE"}).Pluck("id", &ids).Error; err != nil {
		return err
	}
	var links removedMediaLinks
	for batch := range slices.Chunk(ids, purgeBatchSize) {
		for _, table := range []any{&model.MediaProbe{}, &model.MediaSegment{}, &model.MediaSegmentFetch{}} {
			if err := p.tx.Unscoped().Where("media_id IN ?", batch).Delete(table).Error; err != nil {
				return err
			}
		}
		// Completed lookups, scrape results and playback history are historical records.
		pending := p.tx.Unscoped().Where("media_id IN ? AND status = ?", batch, model.ScrapeTaskPending).Delete(&model.ScrapeTask{})
		if pending.Error != nil {
			return pending.Error
		}
		p.queueChanged = p.queueChanged || pending.RowsAffected > 0
		if err := links.take(p.tx, batch); err != nil {
			return err
		}
		res := p.tx.Unscoped().Where("id IN ?", batch).Delete(&model.Media{})
		if res.Error != nil {
			return res.Error
		}
		p.removed += res.RowsAffected
	}
	// Resolve replacements only after the whole selection is gone.
	return links.restore(p.tx)
}

// Keep only links to the removed files in memory. Reinsert surviving links
// with their original IDs, timestamps and playlist positions.
type removedMediaLinks struct {
	favorites []model.Favorite
	items     []model.PlaylistItem
	members   []model.MovieCollectionMember
	sources   map[string]model.Media
}

const versionColumns = "id, library_id, series_id, path, strm_url, title, original_name, year, season_num, episode_num, episode_fraction, tm_db_id, bangumi_id, douban_id, thetvdb_id, width, height, size_bytes, created_at"

func (links *removedMediaLinks) take(tx *gorm.DB, ids []string) error {
	var batch removedMediaLinks
	for _, rows := range []any{&batch.favorites, &batch.items, &batch.members} {
		if err := tx.Unscoped().Clauses(clause.Returning{}).Where("media_id IN ?", ids).Delete(rows).Error; err != nil {
			return err
		}
	}
	linked := map[string]bool{}
	for _, f := range batch.favorites {
		if !f.DeletedAt.Valid {
			linked[f.MediaID] = true
		}
	}
	for _, item := range batch.items {
		if !item.DeletedAt.Valid {
			linked[item.MediaID] = true
		}
	}
	for _, member := range batch.members {
		linked[member.MediaID] = true
	}
	if len(linked) == 0 {
		return nil
	}
	var sources []model.Media
	if err := tx.Unscoped().Select(versionColumns).Where("id IN ?", slices.Collect(maps.Keys(linked))).Find(&sources).Error; err != nil {
		return err
	}
	if links.sources == nil {
		links.sources = map[string]model.Media{}
	}
	for _, m := range sources {
		links.sources[m.ID] = m
	}
	links.favorites = append(links.favorites, batch.favorites...)
	links.items = append(links.items, batch.items...)
	links.members = append(links.members, batch.members...)
	return nil
}

// User links stay within the same library even when two series share an
// external ID. Collections follow movies across libraries by TMDB ID.
type localVersionKey struct{ library, key string }

func localVersion(m model.Media) localVersionKey {
	// A series ID alone cannot tell two unnumbered episodes apart.
	if m.EpisodeNum <= 0 && (m.SeriesID != "" || mediaLooksEpisodicForGrouping(m)) && !mediaLooksLikeTheatricalFeature(&m) {
		return localVersionKey{}
	}
	return localVersionKey{m.LibraryID, mediaVersionGroupKey(m)}
}

func (links *removedMediaLinks) replacements(tx *gorm.DB) (map[string]model.Media, map[int]model.Media, error) {
	versions := map[localVersionKey]model.Media{}
	movies := map[int]model.Media{}
	tmdb := map[int]bool{}
	fallback := map[string]bool{}
	for _, m := range links.sources {
		key := localVersion(m)
		if key.key == "" {
			continue
		}
		versions[key] = model.Media{}
		if m.TMDbID > 0 {
			tmdb[m.TMDbID] = true
		} else {
			fallback[m.LibraryID] = true
		}
	}
	for _, member := range links.members {
		if id := links.sources[member.MediaID].TMDbID; id > 0 {
			movies[id] = model.Media{}
			tmdb[id] = true
		}
	}
	// Restrict the common case to matching provider IDs. Only unmatched
	// sources need a library search for the existing title/year or stem rule.
	var candidates []model.Media
	q := tx.Select(versionColumns).Where("tm_db_id IN ? OR (library_id IN ? AND COALESCE(tm_db_id, 0) = 0)",
		slices.Collect(maps.Keys(tmdb)), slices.Collect(maps.Keys(fallback)))
	if len(movies) > 0 {
		q = q.Where("library_id NOT IN (SELECT id FROM libraries WHERE LOWER(type) = 'music' AND deleted_at IS NULL)")
	}
	// Lock candidates until links have moved. An overlapping purge then
	// sees those links before it removes their new owner.
	err := q.Clauses(clause.Locking{Strength: "KEY SHARE"}).FindInBatches(&candidates, purgeBatchSize, func(_ *gorm.DB, _ int) error {
		for _, m := range candidates {
			key := localVersion(m)
			if prev, ok := versions[key]; ok && (prev.ID == "" || compareMediaVersionsForDisplay(m, prev)) {
				versions[key] = m
			}
			if prev, ok := movies[m.TMDbID]; ok && m.SeasonNum == 0 && m.EpisodeNum == 0 && key.key != "" && (prev.ID == "" || preferMediaVersion(m, prev)) {
				movies[m.TMDbID] = m
			}
		}
		return nil
	}).Error
	if err != nil {
		return nil, nil, err
	}
	replacements := make(map[string]model.Media, len(links.sources))
	for id, m := range links.sources {
		replacements[id] = versions[localVersion(m)]
	}
	return replacements, movies, nil
}

func (links *removedMediaLinks) restore(tx *gorm.DB) error {
	if len(links.sources) == 0 {
		return nil
	}
	replacements, movies, err := links.replacements(tx)
	if err != nil {
		return err
	}
	favorites := links.favorites[:0]
	for _, f := range links.favorites {
		if id := replacements[f.MediaID].ID; id != "" && !f.DeletedAt.Valid {
			f.MediaID = id
			favorites = append(favorites, f)
		}
	}
	if err := links.restorePlaylistItems(tx, replacements); err != nil {
		return err
	}
	members := links.members[:0]
	for _, member := range links.members {
		target := replacements[member.MediaID]
		if id := links.sources[member.MediaID].TMDbID; id > 0 {
			target = movies[id]
		}
		if target.ID == "" {
			continue
		}
		member.MediaID = target.ID
		member.MovieKey = collectionMovieKey(target)
		members = append(members, member)
	}
	// Multiple removed versions can converge on an existing favorite or member.
	for _, rows := range []any{&favorites, &members} {
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).CreateInBatches(rows, purgeBatchSize).Error; err != nil {
			return err
		}
	}
	return nil
}

// Keep the existing entry if its version was already in the playlist.
// Otherwise, when several entries converge, keep the earliest position.
func (links *removedMediaLinks) restorePlaylistItems(tx *gorm.DB, replacements map[string]model.Media) error {
	type pair struct{ PlaylistID, MediaID string }
	lists := map[string]bool{}
	for _, item := range links.items {
		if !item.DeletedAt.Valid && replacements[item.MediaID].ID != "" {
			lists[item.PlaylistID] = true
		}
	}
	if len(lists) == 0 {
		return nil
	}
	var existing []pair
	if err := tx.Model(&model.PlaylistItem{}).Select("playlist_id, media_id").Where("playlist_id IN ?", slices.Collect(maps.Keys(lists))).Scan(&existing).Error; err != nil {
		return err
	}
	seen := make(map[pair]bool, len(existing))
	for _, key := range existing {
		seen[key] = true
	}
	slices.SortFunc(links.items, func(a, b model.PlaylistItem) int { return cmp.Compare(a.Position, b.Position) })
	items := links.items[:0]
	for _, item := range links.items {
		item.MediaID = replacements[item.MediaID].ID
		key := pair{item.PlaylistID, item.MediaID}
		if item.MediaID != "" && !item.DeletedAt.Valid && !seen[key] {
			items = append(items, item)
			seen[key] = true
		}
	}
	return tx.CreateInBatches(&items, purgeBatchSize).Error
}

// Probe and segment requests run outside the transaction. Only lock while
// saving their results, so a concurrent removal either cleans them or wins first.
func withMediaCacheWrite(ctx context.Context, repo *repository.Container, id string, write func(*repository.Container) error) error {
	return repo.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var m model.Media
		if err := tx.Select("id").Clauses(clause.Locking{Strength: "KEY SHARE"}).Where("id = ?", id).Take(&m).Error; err != nil {
			return err
		}
		return write(repository.New(tx))
	})
}
