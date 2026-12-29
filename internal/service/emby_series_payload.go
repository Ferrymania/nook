package service

func (group embySeriesGroup) providerIDs() map[string]string {
	return embyProviderIDs(group.TMDbID, group.BangumiID, group.TheTVDBID, group.DoubanID)
}

func (e *EmbyService) seriesPayload(group embySeriesGroup) map[string]any {
	e.rememberSeriesGroup(group)
	return e.seriesCardPayload(group)
}

// Latest can contain only a slice of a show. Never cache that slice as a
// complete series or it will hide episodes on the following detail request.
func (e *EmbyService) seriesCardPayload(group embySeriesGroup) map[string]any {
	imageTags := map[string]string{}
	backdropTags := []string{}
	if group.PosterURL != "" {
		imageTags["Primary"] = embySeriesArtworkTag(group.ID, embyVirtualPrimaryTagSuffix, group.PosterURL)
	}
	if group.BackdropURL != "" || group.PosterURL != "" {
		backdropTags = append(backdropTags, embySeriesArtworkTag(group.ID, embyVirtualBackdropTagSuffix, firstText(group.BackdropURL, group.PosterURL)))
	}
	lastMediaAdded := group.DateLastMediaAdded
	if lastMediaAdded.IsZero() {
		lastMediaAdded = group.CreatedAt
	}
	item := map[string]any{
		"Id":                 group.ID,
		"Name":               group.Name,
		"ServerId":           embyServerID,
		"Type":               "Series",
		"MediaType":          "Video",
		"IsFolder":           true,
		"ParentId":           group.LibraryID,
		"ProductionYear":     group.Year,
		"Overview":           group.Overview,
		"CommunityRating":    group.Rating,
		"OfficialRating":     group.OfficialRating,
		"RecursiveItemCount": len(group.Episodes),
		"ChildCount":         len(e.seasonsForSeries(group)),
		"DateCreated":        group.CreatedAt,
		"DateLastMediaAdded": lastMediaAdded,
		"ImageTags":          imageTags,
		"BackdropImageTags":  backdropTags,
		"People":             []map[string]any{},
		"ProviderIds":        group.providerIDs(),
		"UserData":           emptyUserData(),
	}
	setEmbyGenres(item, embyMediaGenres(group.Episodes))
	if group.PosterURL != "" {
		item["PrimaryImageTag"] = imageTags["Primary"]
	}
	if premiered, ok := embyPremiereDate(group.ReleaseDate); ok {
		item["PremiereDate"] = premiered.Format(embyPremiereDateLayout)
	}
	return item
}

func (e *EmbyService) seasonPayload(season embySeasonGroup) map[string]any {
	e.rememberSeasonGroup(season)
	imageTags := map[string]string{}
	backdropTags := []string{}
	if season.Series.PosterURL != "" {
		imageTags["Primary"] = embySeriesArtworkTag(season.ID, embyVirtualPrimaryTagSuffix, season.Series.PosterURL)
	}
	if season.Series.BackdropURL != "" || season.Series.PosterURL != "" {
		backdropTags = append(backdropTags, embySeriesArtworkTag(season.ID, embyVirtualBackdropTagSuffix, firstText(season.Series.BackdropURL, season.Series.PosterURL)))
	}
	item := map[string]any{
		"Id":                season.ID,
		"Name":              season.Name,
		"ServerId":          embyServerID,
		"Type":              "Season",
		"MediaType":         "Video",
		"IsFolder":          true,
		"ParentId":          season.SeriesID,
		"SeriesId":          season.SeriesID,
		"SeriesName":        season.Series.Name,
		"OfficialRating":    season.Series.OfficialRating,
		"IndexNumber":       season.SeasonNum,
		"ChildCount":        len(season.Episodes),
		"ImageTags":         imageTags,
		"BackdropImageTags": backdropTags,
		"People":            []map[string]any{},
		"UserData":          emptyUserData(),
	}
	genres := embyMediaGenres(season.Episodes)
	if len(genres) == 0 {
		genres = embyMediaGenres(season.Series.Episodes)
	}
	setEmbyGenres(item, genres)
	if season.Series.PosterURL != "" {
		item["PrimaryImageTag"] = imageTags["Primary"]
		item["SeriesPrimaryImageTag"] = embySeriesArtworkTag(season.Series.ID, embyVirtualPrimaryTagSuffix, season.Series.PosterURL)
	}
	if season.Series.BackdropURL != "" || season.Series.PosterURL != "" {
		item["ParentBackdropItemId"] = season.Series.ID
		item["ParentBackdropImageTags"] = []string{embySeriesArtworkTag(season.Series.ID, embyVirtualBackdropTagSuffix, firstText(season.Series.BackdropURL, season.Series.PosterURL))}
	}
	return item
}
