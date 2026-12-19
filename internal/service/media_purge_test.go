package service

import (
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/Ferrymania/nook/internal/model"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func purgeCount(t *testing.T, db *gorm.DB, row any, id string, want int64) {
	t.Helper()
	var count int64
	require.NoError(t, db.Unscoped().Model(row).Where("media_id = ?", id).Count(&count).Error)
	require.Equal(t, want, count, "%T media_id=%s", row, id)
}

func TestMediaPurgeEntrypoints(t *testing.T) {
	for _, entry := range []string{"detail", "watcher", "scan", "root", "library", "replace", "expired-strm"} {
		t.Run(entry, func(t *testing.T) {
			t.Parallel()
			f := newPathChangeFixture(t)
			m := f.media(t, f.root, "Film.strm", "link")
			ctx, db := t.Context(), f.repos.DB
			sc := &ScannerService{repo: f.repos}
			removed := []any{
				&model.MediaProbe{MediaID: m.ID},
				&model.MediaSegment{MediaID: m.ID, Kind: "intro", Source: "manual"},
				&model.MediaSegmentFetch{MediaID: m.ID, Source: "introdb"},
				&model.Favorite{MediaID: m.ID, UserID: "u"},
				&model.PlaylistItem{MediaID: m.ID, PlaylistID: "list"},
				&model.MovieCollectionMember{MediaID: m.ID, CollectionID: "set", MovieKey: "tmdb:123"},
			}
			retained := []any{
				&model.PlaybackHistory{MediaID: m.ID, UserID: "u", PositionMs: 123},
				&model.MediaSegmentTask{MediaID: m.ID, Status: model.SegmentTaskFound},
			}
			for _, row := range append(removed, retained...) {
				require.NoError(t, db.Create(row).Error)
			}
			for _, status := range []string{model.ScrapeTaskDone, model.ScrapeTaskFailed, model.ScrapeTaskPending} {
				require.NoError(t, db.Create(&model.ScrapeTask{MediaID: m.ID, Status: status}).Error)
			}
			require.NoError(t, db.Create(&model.MediaProbe{MediaID: "unrelated"}).Error)
			before := f.repos.ScrapeTask.Version()
			switch entry {
			case "detail":
				require.NoError(t, f.svc.DeleteMedia(ctx, m.ID, false))
				require.NoError(t, f.svc.DeleteMedia(ctx, m.ID, false))
			case "watcher":
				require.NoError(t, os.Remove(m.Path))
				n, err := sc.RemovePath(ctx, m.Path)
				require.NoError(t, err)
				require.EqualValues(t, 1, n)
			case "scan":
				require.NoError(t, os.Remove(m.Path))
				n, err := sc.pruneMissingMedia(ctx, f.lib.ID, nil)
				require.NoError(t, err)
				require.EqualValues(t, 1, n)
			case "root":
				require.NoError(t, f.svc.DeleteLibraryRoot(ctx, f.lib.ID, f.root.ID))
			case "library":
				require.NoError(t, f.svc.DeleteLibrary(ctx, f.lib.ID))
			case "replace":
				_, err := f.svc.UpdateLibraryRoot(ctx, f.lib.ID, f.root.ID, f.input(t, LibraryPathReplace))
				require.NoError(t, err)
			case "expired-strm":
				require.NoError(t, db.Delete(&m).Error)
				sc.purgeExpiredSTRMTombstones(ctx)
				for _, row := range removed {
					purgeCount(t, db, row, m.ID, 1)
				}
				require.NoError(t, db.Unscoped().Model(&m).Update("deleted_at", time.Now().Add(-8*24*time.Hour)).Error)
				sc.purgeExpiredSTRMTombstones(ctx)
			}
			require.ErrorIs(t, db.Unscoped().First(&model.Media{}, "id = ?", m.ID).Error, gorm.ErrRecordNotFound)
			for _, row := range removed {
				purgeCount(t, db, row, m.ID, 0)
			}
			for _, row := range retained {
				purgeCount(t, db, row, m.ID, 1)
			}
			purgeCount(t, db, &model.MediaProbe{}, "unrelated", 1)
			var statuses []string
			require.NoError(t, db.Unscoped().Model(&model.ScrapeTask{}).Where("media_id = ?", m.ID).Pluck("status", &statuses).Error)
			require.ElementsMatch(t, []string{"done", "failed"}, statuses)
			require.Equal(t, before+1, f.repos.ScrapeTask.Version())
		})
	}
}

func TestMediaPurgeRelinksVersions(t *testing.T) {
	f := newPathChangeFixture(t)
	old := f.media(t, f.root, "old.mkv", "old")
	keep := f.media(t, f.other, "keep.mkv", "keep")
	db, ctx := f.repos.DB, t.Context()
	other := model.Library{Name: "Another", Path: t.TempDir(), Type: "movie", Enabled: true}
	require.NoError(t, db.Create(&other).Error)
	global := model.Media{LibraryID: other.ID, TMDbID: 123, Path: "/other/a.mkv", Width: 4096}
	item := model.PlaylistItem{MediaID: old.ID, PlaylistID: "list", Position: 8}
	for _, row := range []any{
		&model.Favorite{MediaID: old.ID, UserID: "u"},
		&model.Favorite{MediaID: keep.ID, UserID: "u"},
		&model.Favorite{MediaID: old.ID, UserID: "v"},
		&item,
		&model.PlaylistItem{MediaID: old.ID, PlaylistID: "both", Position: 2},
		&model.PlaylistItem{MediaID: keep.ID, PlaylistID: "both", Position: 3},
		&model.MovieCollectionMember{CollectionID: "set", MovieKey: "tmdb:123", MediaID: old.ID},
		&global,
	} {
		require.NoError(t, db.Create(row).Error)
	}
	require.NoError(t, f.svc.DeleteMedia(ctx, old.ID, false))
	purgeCount(t, db, &model.Favorite{}, keep.ID, 2)
	purgeCount(t, db, &model.Favorite{}, old.ID, 0)
	var got model.PlaylistItem
	require.NoError(t, db.First(&got, "id = ?", item.ID).Error)
	require.Equal(t, keep.ID, got.MediaID)
	require.Equal(t, item.Position, got.Position)
	purgeCount(t, db, &model.PlaylistItem{}, keep.ID, 2)
	var both model.PlaylistItem
	require.NoError(t, db.First(&both, "playlist_id = ?", "both").Error)
	require.Equal(t, 3, both.Position)
	require.NoError(t, f.svc.DeleteLibrary(ctx, f.lib.ID))
	purgeCount(t, db, &model.Favorite{}, global.ID, 0)
	purgeCount(t, db, &model.PlaylistItem{}, global.ID, 0)
	purgeCount(t, db, &model.PlaylistItem{}, keep.ID, 0)
	purgeCount(t, db, &model.MovieCollectionMember{}, global.ID, 1)
}

func TestMediaPurgeRollbackAndLateProbe(t *testing.T) {
	probe, repo, m := newProbeFixture(t)
	ctx := t.Context()
	require.NoError(t, repo.DB.Create(&model.MediaProbe{MediaID: m.ID}).Error)
	require.NoError(t, repo.DB.Create(&model.ScrapeTask{MediaID: m.ID, Status: model.ScrapeTaskPending}).Error)
	version := repo.ScrapeTask.Version()
	injected := errors.New("abort purge")
	n, err := withMediaPurge(ctx, repo, func(p *mediaPurge) error {
		if err := p.remove("id = ?", m.ID); err != nil {
			return err
		}
		return injected
	})
	require.ErrorIs(t, err, injected)
	require.Zero(t, n)
	require.Equal(t, version, repo.ScrapeTask.Version())
	purgeCount(t, repo.DB, &model.ScrapeTask{}, m.ID, 1)
	purgeCount(t, repo.DB, &model.MediaProbe{}, m.ID, 1)
	n, err = purgeMedia(ctx, repo, "id = ?", m.ID)
	require.NoError(t, err)
	require.EqualValues(t, 1, n)
	require.ErrorIs(t, probe.persistProbe(ctx, m, chapterProbeResult()), gorm.ErrRecordNotFound)
	probe.markFailure(ctx, m, injected)
	purgeCount(t, repo.DB, &model.MediaProbe{}, m.ID, 0)
}

func TestMediaPurgeLinksStayWithSameEpisode(t *testing.T) {
	f := newPathChangeFixture(t)
	db := f.repos.DB
	for _, m := range []model.Media{
		{Base: model.Base{ID: "removed"}, SeasonNum: 1, EpisodeNum: 2, EpisodeFraction: 0.5},
		{Base: model.Base{ID: "same"}, SeasonNum: 1, EpisodeNum: 2, EpisodeFraction: 0.5},
		{Base: model.Base{ID: "different"}, SeasonNum: 1, EpisodeNum: 2, Width: 3840, Height: 2160},
		{Base: model.Base{ID: "unknown"}},
		{Base: model.Base{ID: "unknown-2"}},
	} {
		m.Title, m.LibraryID, m.Path, m.SeriesID = "Example", f.lib.ID, "/series/"+m.ID+".mkv", "series-one"
		require.NoError(t, db.Create(&m).Error)
	}
	for _, id := range []string{"removed", "unknown"} {
		require.NoError(t, db.Create(&model.Favorite{UserID: "user", MediaID: id}).Error)
		require.NoError(t, f.svc.DeleteMedia(t.Context(), id, false))
	}
	purgeCount(t, db, &model.Favorite{}, "same", 1)
	purgeCount(t, db, &model.Favorite{}, "different", 0)
	purgeCount(t, db, &model.Favorite{}, "unknown-2", 0)
}

func TestMediaPurgeRootAcrossBatches(t *testing.T) {
	f := newPathChangeFixture(t)
	db, ctx := f.repos.DB, t.Context()
	keep := f.media(t, f.other, "lower.mkv", "a")
	rows := make([]model.Media, purgeBatchSize+1)
	for i := range rows {
		rows[i] = model.Media{Base: model.Base{ID: fmt.Sprintf("old-%04d", i)}, LibraryID: f.lib.ID, LibraryRootID: f.root.ID, Title: keep.Title, Path: fmt.Sprintf("/films/%d.mkv", i), TMDbID: 123, Width: 3840, Height: 2160}
	}
	require.NoError(t, db.CreateInBatches(&rows, 100).Error)
	for _, i := range []int{0, purgeBatchSize} {
		require.NoError(t, db.Create(&model.PlaylistItem{PlaylistID: "movie-list", MediaID: rows[i].ID, Position: i}).Error)
		require.NoError(t, db.Create(&model.MediaProbe{MediaID: rows[i].ID}).Error)
	}
	require.NoError(t, f.svc.DeleteLibraryRoot(ctx, f.lib.ID, f.root.ID))
	var entries []model.PlaylistItem
	require.NoError(t, db.Find(&entries).Error)
	require.Len(t, entries, 1)
	require.Equal(t, keep.ID, entries[0].MediaID)
	require.Zero(t, entries[0].Position)
	for _, i := range []int{0, purgeBatchSize} {
		purgeCount(t, db, &model.MediaProbe{}, rows[i].ID, 0)
	}
}
