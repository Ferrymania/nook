package service

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/Ferrymania/nook/internal/model"
)

func TestEmbyListSourcesBoundedQueries(t *testing.T) {
	e := newTestEmbyService(t)
	e.SetSubtitleService(newTestSubtitleService(t, e))
	lib := model.Library{Name: "Movies", Type: "movie", Path: t.TempDir(), Enabled: true}
	require.NoError(t, e.repo.Library.Create(t.Context(), &lib))
	rows := make([]model.Media, 60)
	for i := range rows {
		name := fmt.Sprintf("Movie %02d", i)
		rows[i] = model.Media{LibraryID: lib.ID, Title: name, Path: filepath.Join(lib.Path, name+".mp4")}
		switch i % 3 {
		case 0:
			rows[i].TMDbID = i + 1
		case 1:
			rows[i].BangumiID = i + 1
		}
	}
	require.NoError(t, e.repo.DB.Create(&rows).Error)
	// Count a cold page, including missing probes and empty subtitle directories.
	counts := map[string]int{}
	require.NoError(t, e.repo.DB.Callback().Query().After("gorm:query").Register("test:list-sources", func(tx *gorm.DB) {
		if !tx.DryRun {
			counts[tx.Statement.Table]++
		}
	}))
	page, err := e.Items(t.Context(), ItemsParams{
		ParentID: lib.ID, IncludeItemTypes: []string{"Movie"}, Recursive: true, Limit: len(rows),
	})
	require.NoError(t, err)
	require.Len(t, page["Items"], len(rows))
	require.Equal(t, 1, counts["libraries"])
	require.Equal(t, 1, counts["media_probes"])
	require.LessOrEqual(t, counts["media"], 4) // page, count, parent lookup, versions
}

func TestEmbyListSourcesMatchSingleItem(t *testing.T) {
	e := newTestEmbyService(t)
	ctx := WithContentRatingPolicy(t.Context(), model.ContentRatingPolicy{MaxContentRatingLevel: 30})
	lib := model.Library{Name: "Shows", Type: "tv", Path: t.TempDir(), Enabled: true}
	require.NoError(t, e.repo.Library.Create(ctx, &lib))
	rows := []model.Media{
		{TMDbID: 7, SeasonNum: 1, EpisodeNum: 11, Width: 1280},
		{TMDbID: 7, SeasonNum: 1, EpisodeNum: 11, Width: 1920},
		{TMDbID: 7, SeasonNum: 1, EpisodeNum: 11, EpisodeFraction: .5},
		{TMDbID: 7, SeasonNum: 2, EpisodeNum: 11},
		{TMDbID: 7, SeasonNum: 1, EpisodeNum: 11, ContentRating: model.NewContentRating("R", "US", "tmdb")},
		{TMDbID: 7, SeasonNum: 1, EpisodeNum: 11, LibraryID: "other"},
		{BangumiID: 7, Title: "Anime"},
		{BangumiID: 7, Title: "Anime HD"},
		{Title: "Film", Year: 2020},
		{Title: "FILM", Year: 2020, STRMURL: "https://example.invalid/film.mp4"},
		{Title: "Film", Year: 2022},
		{OriginalName: "Film", Year: 2020},
		{},
	}
	for i := range rows {
		if rows[i].LibraryID == "" {
			rows[i].LibraryID = lib.ID
		}
		rows[i].Path = filepath.Join(lib.Path, fmt.Sprintf("source-%d.mkv", i))
	}
	require.NoError(t, e.repo.DB.Create(&rows).Error)
	for _, probe := range []model.MediaProbe{
		{MediaID: rows[1].ID, Signature: mediaProbeSignature(&rows[1]), Payload: `{"duration_sec":60,"streams":[{"type":"video","width":3840}]}`},
		{MediaID: rows[2].ID, Signature: "stale", Payload: `{"duration_sec":90}`},
		{MediaID: rows[6].ID, Payload: "bad json"},
	} {
		require.NoError(t, e.repo.MediaProbe.Upsert(ctx, &probe))
	}
	// Include two different primary IDs from one group and omit other versions
	// from the page. Each payload should be identical to an individual lookup.
	page := []model.Media{rows[0], rows[1], rows[2], rows[3], rows[6], rows[8], rows[10], rows[11], rows[12]}
	items, err := e.payloadsForDistinctMedia(ctx, page, "")
	require.NoError(t, err)
	require.Len(t, items, len(page))
	for i := range page {
		require.Equal(t, e.itemPayload(ctx, &page[i], false, 0, false), items[i], "row %d", i)
	}
	require.Len(t, items[0]["MediaSources"], 2)
	require.Equal(t, 3840, items[1]["Width"])
	require.Zero(t, items[2]["RunTimeTicks"])
	require.Len(t, items[4]["MediaSources"], 2)
	require.Len(t, items[5]["MediaSources"], 2)
}

func TestEmbyListSourcesSubtitlePlayback(t *testing.T) {
	e := newTestEmbyService(t)
	ctx := t.Context()
	lib := model.Library{Name: "Movies", Type: "movie", Enabled: true}
	require.NoError(t, e.repo.Library.Create(ctx, &lib))
	id := writeTempVideoWithSubtitle(t, e, &lib, ".mkv", ".srt")
	e.SetSubtitleService(newTestSubtitleService(t, e))
	m, err := e.repo.Media.FindByID(ctx, id)
	require.NoError(t, err)
	result, err := parseFullProbeJSON([]byte(fullProbeFixture))
	require.NoError(t, err)
	probe, err := mediaProbeRow(m, result)
	require.NoError(t, err)
	require.NoError(t, e.repo.MediaProbe.Upsert(ctx, probe))
	items, err := e.payloadsForMedia(ctx, []model.Media{*m}, "")
	require.NoError(t, err)
	source := items[0]["MediaSources"].([]map[string]any)[0]
	require.NotContains(t, source, "DirectStreamUrl")
	streams := source["MediaStreams"].([]map[string]any)
	require.Len(t, streams, 4)
	require.Equal(t, 3, streams[3]["Index"])
	require.Equal(t, "/Videos/"+id+"/"+id+"/Subtitles/3/Stream.subrip", streams[3]["DeliveryUrl"])
	var body strings.Builder
	require.NoError(t, e.ServeSubtitleStream(ctx, &body, id, "3", ""))
	require.Contains(t, body.String(), "hello")
	info, err := e.PlaybackInfo(ctx, id, "")
	require.NoError(t, err)
	play := info["MediaSources"].([]map[string]any)[0]
	require.NotEmpty(t, play["DirectStreamUrl"])
	require.Equal(t, streams, play["MediaStreams"])

	// A later playback request must pick up changes made after the list load.
	require.NoError(t, e.repo.DB.Model(probe).Where("media_id = ?", id).Update("signature", "stale").Error)
	info, err = e.PlaybackInfo(ctx, id, "")
	require.NoError(t, err)
	play = info["MediaSources"].([]map[string]any)[0]
	require.Len(t, play["MediaStreams"], 3) // fallback video, audio and external subtitle
}
