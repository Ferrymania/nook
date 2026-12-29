package service

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/Ferrymania/nook/internal/model"
)

func TestTelegramMediaBatchIncludesFailedEpisodesAndUsesMatchedMetadata(t *testing.T) {
	t.Parallel()

	f := newTelegramMediaFixture(t)
	f.baseline(t)
	ctx, db := t.Context(), f.bot.repo.DB
	tv := model.Library{Name: "华语电视剧", Type: "tv", Path: "/tv", Enabled: true}
	require.NoError(t, f.bot.repo.Library.Create(ctx, &tv))

	// The first file has no match. E18 and E20 are still waiting when the
	// other episodes have been scraped and renamed.
	var rows []model.Media
	for ep := 1; ep <= 20; ep++ {
		m := model.Media{
			Base:      model.Base{ID: fmt.Sprintf("ep%02d", ep), CreatedAt: f.now.Add(time.Duration(ep) * 40 * time.Millisecond)},
			LibraryID: tv.ID, Title: "Raw.Release", SeasonNum: 1, EpisodeNum: ep,
			Path: fmt.Sprintf("/tv/反人类暴行 (2025)/Season 01/S01E%02d.strm", ep),
		}
		switch ep {
		case 1:
			m.ScrapeStatus = "no_match"
		case 18, 20:
			m.ScrapeStatus = "pending"
		default:
			m.ScrapeStatus, m.SeriesID, m.TMDbID = "matched", "series-id", 308085
			m.Title, m.Year, m.Overview = "反人类暴行", 2025, "整剧简介"
		}
		rows = append(rows, m)
	}
	require.NoError(t, db.Create(&rows).Error)
	require.False(t, f.step(t, f.now.Add(90*time.Second)))
	require.Empty(t, f.snapshot())

	require.NoError(t, db.Model(&model.Media{}).Where("library_id = ? AND scrape_status = ?", tv.ID, "pending").
		Update("scrape_status", "failed").Error)
	require.True(t, f.step(t, f.now.Add(2*time.Minute)))
	calls := f.snapshot()
	require.Len(t, calls, 1)
	caption := calls[0].Payload["text"]
	require.Contains(t, caption, "反人类暴行 (2025)")
	require.Contains(t, caption, "整剧简介")
	require.Contains(t, caption, "S01E01–E20 · 新增 20 集")
	require.NotContains(t, caption, "失败")
	require.False(t, f.step(t, f.now.Add(10*time.Minute)))
	require.Len(t, f.snapshot(), 1)
}

func TestTelegramMediaLongSeriesOneNotificationAcrossPages(t *testing.T) {
	t.Parallel()

	f := newTelegramMediaFixture(t)
	f.baseline(t)
	ctx, db := t.Context(), f.bot.repo.DB
	tv := model.Library{Name: "Shows", Type: "tv", Path: "/tv", Enabled: true}
	require.NoError(t, f.bot.repo.Library.Create(ctx, &tv))

	// All rows share an import timestamp. The last page still has pending
	// episodes while earlier pages already have series and provider IDs.
	rows := make([]model.Media, 563)
	for i := range rows {
		ep := i + 1
		m := model.Media{
			Base:      model.Base{ID: fmt.Sprintf("ep%03d", ep), CreatedAt: f.now},
			LibraryID: tv.ID, Title: "Show", SeasonNum: 1, EpisodeNum: ep,
			Path: fmt.Sprintf("/tv/Show/Season 1/S01E%03d.strm", ep),
		}
		switch {
		case ep <= 200:
			m.ScrapeStatus, m.SeriesID, m.TMDbID = "matched", "show-id", 123
		case ep <= 400:
			m.ScrapeStatus, m.TMDbID = "matched", 123
		case ep <= 403:
			m.ScrapeStatus = "failed"
		default:
			m.ScrapeStatus = "pending"
		}
		rows[i] = m
	}
	require.NoError(t, db.CreateInBatches(&rows, 100).Error)
	f.add(t, "ep150-movie", "matched", f.now)
	require.NoError(t, db.Create(&model.Media{
		Base:      model.Base{ID: "ep420-other", CreatedAt: f.now},
		LibraryID: tv.ID, Title: "Other show", SeasonNum: 1, EpisodeNum: 1,
		Path: "/tv/Other show/Season 1/S01E01.strm", ScrapeStatus: "matched", TMDbID: 456,
	}).Error)

	step, err := f.bot.processMediaNotification(ctx, f.now.Add(4*time.Minute))
	require.NoError(t, err)
	require.Equal(t, mediaPending, step)
	require.Empty(t, f.snapshot())

	after := f.now.Add(5*time.Minute + time.Second)
	require.True(t, f.step(t, after))
	calls := f.snapshot()
	require.Len(t, calls, 1)
	require.Contains(t, calls[0].Payload["text"], "S01E01–E563 · 新增 563 集")

	// Finishing the scrape must not replay episodes even when unrelated
	// records still hold back the durable notification cursor.
	require.NoError(t, db.Model(&model.Media{}).Where("library_id = ? AND title = ?", tv.ID, "Show").
		Updates(map[string]any{"scrape_status": "matched", "series_id": "show-id", "tm_db_id": 123}).Error)
	for range 8 {
		if !f.step(t, after) {
			break
		}
	}
	calls = f.snapshot()
	require.Len(t, calls, 3)
	require.Contains(t, calls[1].Payload["text"], "ep150-movie")
	require.Contains(t, calls[2].Payload["text"], "Other show")
}
