package service

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/Ferrymania/nook/internal/model"
)

const (
	telegramMediaPageSize   = 200
	telegramSeriesQuietTime = 30 * time.Second
)

type telegramMediaPosition struct {
	CreatedAt time.Time `json:"created_at"`
	MediaID   string    `json:"media_id"`
}

// An episode's title and IDs can change during scraping. A dedicated show
// directory stays the same across seasons and independently scraped files.
func telegramShowDir(m *model.Media, lib *model.Library) string {
	dir := cleanSlashPath(showDirFromEpisodePath(m.Path))
	name := pathBaseSlash(dir)
	if dir == "." || isGenericMediaCategoryFolder(name) || isTechnicalMediaFolder(name) ||
		sameSlashPath(dir, lib.Path) {
		return ""
	}
	// A release folder like "Show (2025) [全集]" still identifies one show.
	switch strings.ToLower(name) {
	case "合集", "全集", "collection", "collections", "complete series":
		return ""
	}
	for _, root := range lib.Roots {
		if sameSlashPath(dir, root.Path) {
			return ""
		}
	}
	return dir
}

func telegramSameSeries(a, b *model.Media, lib *model.Library) bool {
	if a.LibraryID != b.LibraryID || b.EpisodeNum <= 0 || !mediaIsEpisodic(b, lib) {
		return false
	}
	// Preserve explicit series links. A title-derived link may change when
	// the scraper replaces a release name with the localized title.
	if a.SeriesID != "" && b.SeriesID != "" {
		if a.SeriesID == b.SeriesID {
			return true
		}
		if !hasDerivedSeriesLink(a) && !hasDerivedSeriesLink(b) {
			return false
		}
	}
	// A provider ID can belong to an individual episode, not the show.
	dirA, dirB := telegramShowDir(a, lib), telegramShowDir(b, lib)
	if dirA != "" || dirB != "" {
		return dirA == dirB
	}
	// Flat libraries have no reliable directory to group by.
	switch {
	case a.TMDbID > 0 && b.TMDbID > 0:
		return a.TMDbID == b.TMDbID
	case a.BangumiID > 0 && b.BangumiID > 0:
		return a.BangumiID == b.BangumiID
	case a.TheTVDBID != "" && b.TheTVDBID != "":
		return a.TheTVDBID == b.TheTVDBID
	case a.DoubanID != "" && b.DoubanID != "":
		return a.DoubanID == b.DoubanID
	}
	title := func(m *model.Media) string {
		return strings.Join(strings.Fields(seriesTitleKey(m.Title)), " ")
	}
	name := title(a)
	return name != "" && a.Year == b.Year && strings.EqualFold(name, title(b))
}

func telegramEpisodeSummary(media []model.Media) (string, int) {
	type episode struct {
		season, number int
		fraction       float64
	}
	episodes := make([]episode, 0, len(media))
	seen := map[string]bool{}
	for _, m := range media {
		if m.EpisodeNum <= 0 {
			continue
		}
		key := fmt.Sprintf("%d:%s", m.SeasonNum, FormatEpisodeNumber(m.EpisodeNum, m.EpisodeFraction))
		if seen[key] {
			continue
		}
		seen[key] = true
		episodes = append(episodes, episode{m.SeasonNum, m.EpisodeNum, m.EpisodeFraction})
	}
	sort.Slice(episodes, func(i, j int) bool {
		a, b := episodes[i], episodes[j]
		if a.season != b.season {
			return a.season < b.season
		}
		if a.number != b.number {
			return a.number < b.number
		}
		return a.fraction < b.fraction
	})
	label := func(e episode) string { return fmt.Sprintf("E%02d", e.number) + episodeFractionSuffix(e.fraction) }
	var seasons []string
	for i := 0; i < len(episodes); {
		season := episodes[i].season
		var parts []string
		for i < len(episodes) && episodes[i].season == season {
			start, end := episodes[i], episodes[i]
			i++
			for i < len(episodes) && end.fraction == 0 && episodes[i].fraction == 0 && episodes[i].season == season && episodes[i].number == end.number+1 {
				end = episodes[i]
				i++
			}
			part := label(start)
			if end.number != start.number {
				part += "–" + label(end)
			}
			parts = append(parts, part)
		}
		seasons = append(seasons, fmt.Sprintf("S%02d", season)+strings.Join(parts, "、"))
	}
	return strings.Join(seasons, "；"), len(episodes)
}

func telegramMediaReadyAt(m *model.Media) time.Time {
	if m.ScrapeStatus == "pending" || m.ScrapeStatus == "" {
		return m.CreatedAt.Add(telegramMediaMetadataWait)
	}
	return m.CreatedAt.Add(telegramMediaSettleTime)
}

type telegramSeriesBatch struct {
	episodes       []model.Media
	sent           map[string]bool
	representative int
	readyAt        time.Time
}

func newTelegramSeriesBatch(first model.Media, cursor telegramMediaCursor) *telegramSeriesBatch {
	b := &telegramSeriesBatch{sent: make(map[string]bool, len(cursor.SentAhead))}
	for _, p := range cursor.SentAhead {
		b.sent[p.MediaID] = true
	}
	b.add(&first)
	return b
}

func (b *telegramSeriesBatch) add(m *model.Media) {
	if m.ScrapeStatus == "matched" && len(b.episodes) > 0 && b.episodes[b.representative].ScrapeStatus != "matched" {
		b.representative = len(b.episodes)
	}
	b.episodes = append(b.episodes, *m)
	// Each scrape's deadline runs from ingestion, concurrently with the quiet period.
	if deadline := telegramMediaReadyAt(m); deadline.After(b.readyAt) {
		b.readyAt = deadline
	}
}

func (b *telegramSeriesBatch) quietAt() time.Time {
	return b.episodes[len(b.episodes)-1].CreatedAt.Add(telegramSeriesQuietTime)
}

func (b *telegramSeriesBatch) ready(now time.Time) bool {
	return !now.Before(b.quietAt()) && !now.Before(b.readyAt)
}

// Read in (created_at, id) order. Only this show's arrivals extend the batch.
// Stop at a quiet gap even if the worker is catching up after a restart.
func (b *telegramSeriesBatch) collect(rows []model.Media, lib *model.Library) bool {
	for i := range rows {
		m := &rows[i]
		if m.CreatedAt.After(b.quietAt()) {
			return false
		}
		rep := &b.episodes[b.representative]
		if b.sent[m.ID] || !telegramSameSeries(rep, m, lib) {
			continue
		}
		b.add(m)
	}
	return true
}

func advanceTelegramMediaCursor(cursor telegramMediaCursor, rows, delivered []model.Media) telegramMediaCursor {
	acked := make(map[string]telegramMediaPosition, len(cursor.SentAhead)+len(delivered))
	for _, p := range cursor.SentAhead {
		acked[p.MediaID] = p
	}
	for _, m := range delivered {
		acked[m.ID] = telegramMediaPosition{CreatedAt: m.CreatedAt, MediaID: m.ID}
	}
	for _, m := range rows {
		if _, ok := acked[m.ID]; !ok {
			break
		}
		cursor.CreatedAt, cursor.MediaID = m.CreatedAt, m.ID
	}
	cursor.SentAhead = nil
	for _, p := range acked {
		if p.CreatedAt.After(cursor.CreatedAt) || (p.CreatedAt.Equal(cursor.CreatedAt) && p.MediaID > cursor.MediaID) {
			cursor.SentAhead = append(cursor.SentAhead, p)
		}
	}
	sort.Slice(cursor.SentAhead, func(i, j int) bool {
		a, b := cursor.SentAhead[i], cursor.SentAhead[j]
		if a.CreatedAt.Equal(b.CreatedAt) {
			return a.MediaID < b.MediaID
		}
		return a.CreatedAt.Before(b.CreatedAt)
	})
	return cursor
}
