package service

import (
	"context"
	"fmt"
	"net/url"
)

// GetTVSeasonYear 用于核对后续季文件中的年份，不使用整剧首播年来代替。
func (t *TMDbProvider) GetTVSeasonYear(ctx context.Context, tmdbID, season int) (int, error) {
	apiKey := t.resolveAPIKey(ctx)
	if apiKey == "" || tmdbID <= 0 || season < 0 {
		return 0, fmt.Errorf("tmdb: season identity unavailable")
	}
	q := url.Values{"api_key": {apiKey}, "language": {tmdbMetadataLanguage(ctx)}}
	u := fmt.Sprintf("%s/tv/%d/season/%d?%s", t.resolveBaseURL(ctx), tmdbID, season, q.Encode())
	var r struct {
		AirDate string `json:"air_date"`
	}
	if err := t.getJSON(ctx, u, &r); err != nil {
		return 0, err
	}
	if len(r.AirDate) < 4 {
		return 0, nil
	}
	var year int
	_, err := fmt.Sscanf(r.AirDate[:4], "%d", &year)
	return year, err
}

func (t *TMDbProvider) GetTVEpisodeDetails(ctx context.Context, tmdbID, season, episode int) (*TMDbEpisodeDetails, error) {
	if tmdbID <= 0 || episode <= 0 {
		return nil, nil
	}
	apiKey := t.resolveAPIKey(ctx)
	if apiKey == "" {
		return nil, nil
	}
	base := t.resolveBaseURL(ctx)
	q := url.Values{}
	q.Set("api_key", apiKey)
	q.Set("language", tmdbMetadataLanguage(ctx))
	u := base + "/tv/" + fmt.Sprint(tmdbID) + "/season/" + fmt.Sprint(season) + "/episode/" + fmt.Sprint(episode) + "?" + q.Encode()
	var r tmdbEpisodeResponse
	if err := t.getJSON(ctx, u, &r); err != nil {
		return nil, err
	}
	return t.episodeDetails(r), nil
}

type tmdbEpisodeResponse struct {
	EpisodeNumber int     `json:"episode_number"`
	SeasonNumber  int     `json:"season_number"`
	Name          string  `json:"name"`
	Overview      string  `json:"overview"`
	StillPath     string  `json:"still_path"`
	AirDate       string  `json:"air_date"`
	VoteAverage   float32 `json:"vote_average"`
	Runtime       int     `json:"runtime"`
}

func (t *TMDbProvider) episodeDetails(r tmdbEpisodeResponse) *TMDbEpisodeDetails {
	details := &TMDbEpisodeDetails{
		Name:     r.Name,
		Overview: r.Overview,
		Rating:   r.VoteAverage,
		Runtime:  r.Runtime,
	}
	if r.StillPath != "" {
		details.StillURL = t.imgCDN + "/w500" + r.StillPath
	}
	if len(r.AirDate) >= 4 {
		_, _ = fmt.Sscanf(r.AirDate[:4], "%d", &details.AirYear)
	}
	return details
}

func (t *TMDbProvider) getSeasonEpisodes(ctx context.Context, id, season int) (map[int]*TMDbEpisodeDetails, error) {
	q := url.Values{"api_key": {t.resolveAPIKey(ctx)}, "language": {tmdbMetadataLanguage(ctx)}}
	u := fmt.Sprintf("%s/tv/%d/season/%d?%s", t.resolveBaseURL(ctx), id, season, q.Encode())
	var response struct {
		Episodes []tmdbEpisodeResponse `json:"episodes"`
	}
	if err := t.getJSON(ctx, u, &response); err != nil {
		// Do not pass the request URL (including API key) to the queue.
		return nil, fmt.Errorf("TMDb 获取第 %d 季失败", season)
	}
	episodes := make(map[int]*TMDbEpisodeDetails, len(response.Episodes))
	for _, episode := range response.Episodes {
		if episode.EpisodeNumber > 0 && episode.SeasonNumber == season {
			episodes[episode.EpisodeNumber] = t.episodeDetails(episode)
		}
	}
	return episodes, nil
}

func (t *TMDbProvider) GetTVEpisodeCount(ctx context.Context, tmdbID int) (int, error) {
	if tmdbID <= 0 {
		return 0, nil
	}
	apiKey := t.resolveAPIKey(ctx)
	if apiKey == "" {
		return 0, nil
	}
	base := t.resolveBaseURL(ctx)
	q := url.Values{}
	q.Set("api_key", apiKey)
	q.Set("language", tmdbMetadataLanguage(ctx))
	u := base + "/tv/" + fmt.Sprint(tmdbID) + "?" + q.Encode()
	var r struct {
		NumberOfEpisodes int `json:"number_of_episodes"`
	}
	if err := t.getJSON(ctx, u, &r); err != nil {
		return 0, err
	}
	return r.NumberOfEpisodes, nil
}
