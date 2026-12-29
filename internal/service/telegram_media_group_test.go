package service

import (
	"encoding/json"
	"fmt"
	"html"
	"strings"
	"testing"
	"time"

	"github.com/Ferrymania/nook/internal/model"
)

func telegramEpisodeFixture(id string, season, episode int, when time.Time) model.Media {
	return model.Media{Base: model.Base{ID: id, CreatedAt: when}, LibraryID: "library", Title: "同一部剧", Year: 2026, TMDbID: 123, SeasonNum: season, EpisodeNum: episode, ScrapeStatus: "matched"}
}

func TestTelegramEpisodeSummary(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name  string
		media []model.Media
		label string
		count int
	}{
		{"consecutive", []model.Media{{SeasonNum: 1, EpisodeNum: 12}, {SeasonNum: 1, EpisodeNum: 11}}, "S01E11–E12", 2},
		{"gaps", []model.Media{{SeasonNum: 1, EpisodeNum: 1}, {SeasonNum: 1, EpisodeNum: 3}, {SeasonNum: 1, EpisodeNum: 4}}, "S01E01、E03–E04", 3},
		{"seasons", []model.Media{{SeasonNum: 2, EpisodeNum: 1}, {SeasonNum: 0, EpisodeNum: 2}, {SeasonNum: 1, EpisodeNum: 12}}, "S00E02；S01E12；S02E01", 3},
		{"versions", []model.Media{{SeasonNum: 1, EpisodeNum: 11}, {SeasonNum: 1, EpisodeNum: 11}, {SeasonNum: 1, EpisodeNum: 12}}, "S01E11–E12", 2},
		{"fraction", []model.Media{{SeasonNum: 1, EpisodeNum: 11}, {SeasonNum: 1, EpisodeNum: 11, EpisodeFraction: 0.5}, {SeasonNum: 1, EpisodeNum: 12}}, "S01E11、E11.5、E12", 3},
		{"unknown", []model.Media{{SeasonNum: 1, EpisodeNum: 0}}, "", 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			label, count := telegramEpisodeSummary(tc.media)
			if label != tc.label || count != tc.count {
				t.Fatalf("summary=%q/%d, want %q/%d", label, count, tc.label, tc.count)
			}
		})
	}
}

func TestTelegramMediaGroupIdentityBoundaries(t *testing.T) {
	t.Parallel()

	lib := model.Library{Type: "tv"}
	m := telegramEpisodeFixture("a", 1, 11, time.Now())
	same := m
	same.Title = "别名"
	same.EpisodeNum = 12
	same.SeasonNum = 2
	if !telegramSameSeries(&m, &same, &lib) {
		t.Fatal("provider identity did not group aliases/seasons")
	}
	for _, tc := range []struct {
		name   string
		change func(*model.Media)
	}{
		{"library", func(m *model.Media) { m.LibraryID = "other" }},
		{"provider", func(m *model.Media) { m.TMDbID = 456 }},
		{"unknown-episode", func(m *model.Media) { m.EpisodeNum = 0 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			other := m
			tc.change(&other)
			if telegramSameSeries(&m, &other, &lib) {
				t.Fatal("different media merged")
			}
		})
	}
	m.TMDbID = 0
	same = m
	same.Year = 2025
	if telegramSameSeries(&m, &same, &lib) {
		t.Fatal("same title from different years merged without provider identity")
	}
	m.EpisodeNum = 0
	m.SeasonNum = 0
	if telegramSameSeries(&same, &m, &model.Library{Type: "movie"}) {
		t.Fatal("film classified as series group")
	}
}

func TestTelegramSeriesDirectoryAndEpisodeIDs(t *testing.T) {
	t.Parallel()

	lib := model.Library{Type: "tv", Path: "/custom", Roots: []model.LibraryRoot{{Path: "/secondary"}}}
	a := telegramEpisodeFixture("a", 1, 1, time.Now())
	b := telegramEpisodeFixture("b", 2, 1, a.CreatedAt)
	a.Path = "/custom/作品 (2025) [全集]/Season 1/S01E01.strm"
	b.Path = "/custom/作品 (2025) [全集]/第2季/S02E01.strm"
	b.TMDbID, b.Title = 456, "别名"
	if !telegramSameSeries(&a, &b, &lib) {
		t.Fatal("different episode IDs split the same show directory")
	}
	a.SeriesID, b.SeriesID = "series", "another-series"
	if telegramSameSeries(&a, &b, &lib) {
		t.Fatal("merged different explicit series links")
	}
	b.SeriesID = a.SeriesID
	if !telegramSameSeries(&a, &b, &lib) {
		t.Fatal("provider episode IDs overrode a shared series link")
	}
	a.SeriesID, b.SeriesID, b.TMDbID = "", "", 0
	for _, dir := range []string{"/custom", "/secondary", "/custom/电视剧", "/custom/合集"} {
		a.Path, b.Path = dir+"/A.S01E01.mkv", dir+"/B.S02E01.mkv"
		if telegramSameSeries(&a, &b, &lib) {
			t.Fatalf("shared directory %q merged unrelated shows", dir)
		}
	}
}

func TestTelegramMediaGroupWaitsForQuietWindowAndMetadata(t *testing.T) {
	t.Parallel()

	start := time.Now().UTC().Truncate(time.Second)
	first := telegramEpisodeFixture("a", 1, 11, start)
	second := telegramEpisodeFixture("c", 1, 12, start.Add(20*time.Second))
	movie := model.Media{Base: model.Base{ID: "b", CreatedAt: start.Add(10 * time.Second)}, LibraryID: "library", Title: "电影", ScrapeStatus: "matched"}
	rows := []model.Media{first, movie, second}
	lib := model.Library{Type: "movie"}
	collect := func(now time.Time) ([]model.Media, bool) {
		batch := newTelegramSeriesBatch(rows[0], telegramMediaCursor{})
		batch.collect(rows[1:], &lib)
		return batch.episodes, batch.ready(now)
	}
	if _, ready := collect(start.Add(40 * time.Second)); ready {
		t.Fatal("did not wait for burst to finish")
	}
	group, ready := collect(start.Add(51 * time.Second))
	if !ready || len(group) != 2 || group[0].ID != "a" || group[1].ID != "c" {
		t.Fatalf("interleaved group=%+v ready=%v", group, ready)
	}
	rows[2].ScrapeStatus = "pending"
	if _, ready := collect(start.Add(time.Minute)); ready {
		t.Fatal("included an episode still waiting for metadata")
	}
	if group, ready := collect(start.Add(6 * time.Minute)); !ready || len(group) != 2 {
		t.Fatal("pending metadata blocked group forever")
	}
	rows = rows[:1]
	for i := 1; i <= 7; i++ {
		rows = append(rows, telegramEpisodeFixture(fmt.Sprint(i), 1, 11+i, start.Add(time.Duration(i)*20*time.Second)))
	}
	if _, ready := collect(start.Add(151 * time.Second)); ready {
		t.Fatal("split an ongoing import at the old two-minute limit")
	}
	rows = append(rows, telegramEpisodeFixture("later", 1, 19, start.Add(180*time.Second)))
	if group, ready := collect(start.Add(200 * time.Second)); !ready || len(group) != 8 {
		t.Fatal("a later batch extended the first batch across a quiet gap")
	}
}

func TestTelegramMediaCursorDoesNotSkipInterleavedRows(t *testing.T) {
	t.Parallel()

	when := time.Now().UTC().Truncate(time.Second)
	rows := []model.Media{
		telegramEpisodeFixture("a", 1, 11, when),
		{Base: model.Base{ID: "b", CreatedAt: when}, Title: "电影"},
		telegramEpisodeFixture("c", 1, 12, when),
		telegramEpisodeFixture("d", 1, 1, when),
	}
	cursor := telegramMediaCursor{CreatedAt: when.Add(-time.Minute), MediaID: "old", Destination: "configured"}
	cursor = advanceTelegramMediaCursor(cursor, rows, []model.Media{rows[0], rows[2]})
	if cursor.MediaID != "a" || len(cursor.SentAhead) != 1 || cursor.SentAhead[0].MediaID != "c" {
		t.Fatalf("skipped intervening film: %+v", cursor)
	}
	// The sparse acknowledgements survive restart and are folded into the main
	// cursor only after the intervening film has been sent.
	raw, err := json.Marshal(cursor)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &cursor); err != nil {
		t.Fatal(err)
	}
	cursor = advanceTelegramMediaCursor(cursor, rows[1:], []model.Media{rows[1]})
	if cursor.MediaID != "c" || len(cursor.SentAhead) != 0 {
		t.Fatalf("replayed episode or skipped other series: %+v", cursor)
	}
	// Removing the unsent film must also let the cursor pass the already-sent
	// later episode without producing a duplicate message.
	cursor = telegramMediaCursor{CreatedAt: when, MediaID: "a", SentAhead: []telegramMediaPosition{{CreatedAt: when, MediaID: "c"}}}
	cursor = advanceTelegramMediaCursor(cursor, rows[2:], nil)
	if cursor.MediaID != "c" || len(cursor.SentAhead) != 0 {
		t.Fatalf("deleted intervening row blocked cursor: %+v", cursor)
	}
}

func TestTelegramGroupedCaptionShowsOneRange(t *testing.T) {
	t.Parallel()

	when := time.Now()
	first := telegramEpisodeFixture("a", 1, 11, when)
	second := telegramEpisodeFixture("b", 1, 12, when)
	first.Overview = "一部剧的简介"
	got := formatTelegramMediaNotification(first, model.Library{Name: "华语电视剧", Type: "tv"}, nil, first, second)
	if !strings.Contains(got, "集数：S01E11–E12 · 新增 2 集") || strings.Count(got, "简介") != 2 || strings.Count(got, "Nook 剧集入库通知") != 1 {
		t.Fatalf("grouped caption=%s", got)
	}
}

func TestTelegramGroupedCaptionHonorsLimit(t *testing.T) {
	t.Parallel()

	first := telegramEpisodeFixture("first", 1, 1, time.Now())
	first.Title, first.Overview, first.Genres = strings.Repeat("长剧名", 80), strings.Repeat("剧情😀<&>", 500), strings.Repeat("类型", 100)
	var episodes []model.Media
	for i := 1; i <= 563; i++ {
		episodes = append(episodes, telegramEpisodeFixture("episode", i, i, first.CreatedAt))
	}
	caption := formatTelegramMediaNotification(first, model.Library{Name: strings.Repeat("媒体库", 100), Type: "tv"}, []map[string]any{{"Type": "Actor", "Name": strings.Repeat("演员", 100)}}, episodes...)
	plain := html.UnescapeString(strings.ReplaceAll(strings.ReplaceAll(caption, "<b>", ""), "</b>", ""))
	if telegramTextLength(plain) > telegramMediaCaptionLimit || !strings.Contains(plain, "新增 563 集") {
		t.Fatalf("caption length=%d: %s", telegramTextLength(plain), caption)
	}
}
