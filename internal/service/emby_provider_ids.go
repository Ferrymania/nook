package service

import (
	"slices"
	"strconv"
	"strings"

	"github.com/Ferrymania/nook/internal/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type embyProviderID struct {
	provider string
	value    string
}

// A nil filter means the parameter was omitted. An empty, non-nil filter
// means the parameter was present but contained no usable IDs.
type embyProviderIDFilter []embyProviderID

func parseEmbyProviderIDFilter(raw string) embyProviderIDFilter {
	if raw == "" {
		return nil
	}
	ids := embyProviderIDFilter{}
	for _, pair := range strings.Split(raw, ",") {
		provider, value, ok := strings.Cut(pair, ".")
		provider = canonicalEmbyProvider(provider)
		value = strings.TrimSpace(value)
		if !ok || provider == "" || value == "" {
			continue
		}
		if provider == "tmdb" || provider == "bangumi" {
			number, err := strconv.Atoi(value)
			if err != nil || number <= 0 {
				continue
			}
			value = strconv.Itoa(number)
		}
		ids = append(ids, embyProviderID{provider: provider, value: value})
	}
	return ids
}

func canonicalEmbyProvider(provider string) string {
	provider = strings.ToLower(strings.TrimSpace(provider))
	switch provider {
	case "tmdbid":
		return "tmdb"
	case "tvdbid", "thetvdb":
		return "tvdb"
	case "imdbid":
		return "imdb"
	default:
		return provider
	}
}

func (filter embyProviderIDFilter) applyToMedia(q *gorm.DB) *gorm.DB {
	if filter == nil {
		return q
	}
	var matches []clause.Expression
	for _, id := range filter {
		var column string
		var value any = id.value
		switch id.provider {
		case "tmdb":
			column = "tm_db_id"
			value, _ = strconv.Atoi(id.value)
		case "bangumi":
			column = "bangumi_id"
			value, _ = strconv.Atoi(id.value)
		case "tvdb":
			column = "thetvdb_id"
		case "douban":
			column = "douban_id"
		default:
			continue
		}
		matches = append(matches, clause.Eq{Column: clause.Column{Table: "media", Name: column}, Value: value})
	}
	if len(matches) == 0 {
		return q.Where("1 = 0")
	}
	return q.Where(clause.Or(matches...))
}

func (filter embyProviderIDFilter) matchesIDs(ids map[string]string) bool {
	if filter == nil {
		return true
	}
	for provider, value := range ids {
		if value == "" {
			continue
		}
		provider = canonicalEmbyProvider(provider)
		for _, id := range filter {
			if id.provider == provider && strings.EqualFold(id.value, value) {
				return true
			}
		}
	}
	return false
}

func (filter embyProviderIDFilter) matchesItem(item map[string]any) bool {
	if filter == nil {
		return true
	}
	switch raw := item["ProviderIds"].(type) {
	case map[string]string:
		return filter.matchesIDs(raw)
	case map[string]any:
		ids := make(map[string]string, len(raw))
		for provider, value := range raw {
			ids[provider] = anyString(value)
		}
		return filter.matchesIDs(ids)
	default:
		return false
	}
}

func (filter embyProviderIDFilter) filterSeries(groups []embySeriesGroup) []embySeriesGroup {
	if filter == nil {
		return groups
	}
	return slices.DeleteFunc(groups, func(group embySeriesGroup) bool {
		return !filter.matchesIDs(group.providerIDs())
	})
}

func embyMediaProviderIDs(m *model.Media) map[string]string {
	return embyProviderIDs(m.TMDbID, m.BangumiID, m.TheTVDBID, m.DoubanID)
}

func embyProviderIDs(tmdbID, bangumiID int, tvdbID, doubanID string) map[string]string {
	ids := map[string]string{"Tmdb": intToStr(tmdbID), "Bangumi": intToStr(bangumiID)}
	if tvdbID != "" {
		ids["Tvdb"] = tvdbID
	}
	if doubanID != "" {
		ids["Douban"] = doubanID
	}
	return ids
}

func anyString(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}
