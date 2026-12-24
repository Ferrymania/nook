package service

import (
	"fmt"
	"strings"
)

// ExternalMediaResult is a metadata candidate from an online catalog. It is
// intentionally separate from model.Media because the item may not exist in
// the local library yet.
type ExternalMediaResult struct {
	Source       string   `json:"source"`
	MediaType    string   `json:"media_type,omitempty"`
	Title        string   `json:"title"`
	OriginalName string   `json:"original_name,omitempty"`
	Overview     string   `json:"overview,omitempty"`
	PosterURL    string   `json:"poster_url,omitempty"`
	BackdropURL  string   `json:"backdrop_url,omitempty"`
	Year         int      `json:"year,omitempty"`
	ReleaseDate  string   `json:"release_date,omitempty"`
	Rating       float32  `json:"rating,omitempty"`
	TMDbID       int      `json:"tmdb_id,omitempty"`
	BangumiID    int      `json:"bangumi_id,omitempty"`
	DoubanID     string   `json:"douban_id,omitempty"`
	TheTVDBID    string   `json:"thetvdb_id,omitempty"`
	Languages    []string `json:"languages,omitempty"`
	Countries    []string `json:"countries,omitempty"`
	Genres       []string `json:"genres,omitempty"`
}

func dedupeExternalMedia(in []ExternalMediaResult) []ExternalMediaResult {
	seen := map[string]struct{}{}
	out := make([]ExternalMediaResult, 0, len(in))
	for _, item := range in {
		key := item.Source + ":" + strings.ToLower(item.Title)
		if item.TMDbID > 0 {
			key = fmt.Sprintf("tmdb:%d:%s", item.TMDbID, item.MediaType)
		} else if item.BangumiID > 0 {
			key = fmt.Sprintf("bangumi:%d", item.BangumiID)
		} else if item.DoubanID != "" {
			key = "douban:" + item.DoubanID
		}
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, item)
	}
	return out
}
