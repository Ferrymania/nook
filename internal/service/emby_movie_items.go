package service

import (
	"context"
	"sort"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/Ferrymania/nook/internal/model"
	"github.com/Ferrymania/nook/internal/repository"
)

// movieLibraryHasEpisodicContent 报告电影类型库里是否混入了「剧集结构」内容
// (有季集号且路径形如剧集,例如 .../国产剧/某剧/Season 01/某剧 - S01E01.mkv)。
// 用于决定是否需要走 movieLibraryItems 把这些内容聚成 Series 卡片。普通电影库
// 没有这类行时返回 false,继续走常规 mediaItems。
func (e *EmbyService) movieLibraryHasEpisodicContent(ctx context.Context, libraryID string) (bool, error) {
	clause, args := embyLikelyEpisodicPathSQL()
	if clause == "" {
		return false, nil
	}
	q := e.repo.DB.WithContext(ctx).Model(&model.Media{}).
		Where("library_id = ?", libraryID).
		Where("(season_num > 0 OR episode_num > 0) AND ("+clause+")", args...)
	var found int
	result := q.Select("1").Limit(1).Find(&found)
	return result.RowsAffected > 0, result.Error
}

// movieLibraryItems 处理电影类型库的常规浏览,返回「真正的电影(Movie)」与
// 「库内剧集结构内容聚成的 Series 卡片」的合并列表(按 DateCreated 倒序分页)。
// 与 mediaItems 的区别: 后者会把剧集结构行当散装 Episode 漏出;这里改为聚合成
// Series,从根本上消除「电影库里整部剧被拆成单集」的现象。
func (e *EmbyService) movieLibraryItems(ctx context.Context, p ItemsParams) (map[string]any, error) {
	cacheKey := e.embyItemsCacheKey(ctx, "movie-library-items-v1", p)
	var cached embyItemsCacheValue
	if !p.catalogueFiltered() && e.cache != nil && e.cache.GetJSON(ctx, cacheKey, &cached) {
		e.rememberArtworkRefs(cached.Artwork)
		return map[string]any{
			"Items":            cached.Items,
			"TotalRecordCount": int(cached.TotalRecordCount),
			"StartIndex":       cached.StartIndex,
		}, nil
	}

	base := e.applyUserMediaVisibility(ctx, e.repo.DB.WithContext(ctx).Model(&model.Media{}), p.UserID)
	if p.ParentID != "" {
		base = base.Where("media.library_id = ?", p.ParentID)
	}
	if p.SearchTerm != "" {
		likeOp := repository.LikeOperator(e.repo.DB)
		term := "%" + p.SearchTerm + "%"
		base = base.Where("media.title "+likeOp+" ? OR media.original_name "+likeOp+" ?", term, term)
	}
	if containsEmbyFilter(p.Filters, "IsFavorite") {
		if strings.TrimSpace(p.UserID) == "" {
			return emptyItemsEnvelope(p.StartIndex), nil
		}
		base = base.Joins("JOIN favorites ON favorites.media_id = media.id AND favorites.user_id = ? AND favorites.deleted_at IS NULL", p.UserID)
	}
	base = base.Session(&gorm.Session{})
	sortKey := primarySupportedEmbySort(p.SortBy, false)
	providerIDs := parseEmbyProviderIDFilter(p.AnyProviderIDEquals)
	ctx = e.withPayloadCache(ctx)

	paths, args := embyLikelyEpisodicPathSQL()
	args = append([]any{e.episodicLibraryIDs(ctx)}, args...)
	episodes := base.Where("(season_num > 0 OR episode_num > 0) AND (media.library_id IN (?) OR "+paths+")", args...).
		Order(mediaReleaseOrderSQL(true)).Limit(embySeriesGroupingLimit).Session(&gorm.Session{})
	seriesGroups, err := e.mixedSeriesCandidates(ctx, episodes, p, sortKey)
	if err != nil {
		return nil, err
	}
	seriesGroups = p.filterSeries(providerIDs.filterSeries(seriesGroups))

	// Keep the same version identity and preference rules as playback. Only
	// the presence of a STRM URL matters when choosing the primary version.
	movieQ := e.filterMovieItems(ctx, p.applyMedia(providerIDs.applyToMedia(base))).
		Session(&gorm.Session{})
	var movieRows []model.Media
	if err := movieQ.Select(mixedMovieColumns).Order(mediaReleaseOrderSQL(true)).
		Limit(embySeriesGroupingLimit).Find(&movieRows).Error; err != nil {
		return nil, err
	}
	movieRows = e.collapseMediaVersionRows(ctx, movieRows)

	// Merge before sorting/paging, so a mixed-type page includes both kinds.
	type entry struct {
		sortAt time.Time
		name   string
		rating float32
		media  *model.Media
		group  *embySeriesGroup
	}
	entries := make([]entry, 0, len(seriesGroups)+len(movieRows))
	for i := range seriesGroups {
		group := &seriesGroups[i]
		at := embySeriesReleaseSortTime(*group)
		switch sortKey {
		case "datecreated":
			at = group.CreatedAt
		case "datelastcontentadded", "datelastmediaadded":
			at = group.DateLastMediaAdded
		}
		entries = append(entries, entry{sortAt: at, name: group.Name, rating: group.Rating, group: group})
	}
	for i := range movieRows {
		media := &movieRows[i]
		at := embyMediaReleaseSortTime(*media)
		switch sortKey {
		case "datecreated", "datelastcontentadded", "datelastmediaadded":
			at = media.CreatedAt
		}
		entries = append(entries, entry{sortAt: at, name: media.Title, rating: media.Rating, media: media})
	}
	ascending := strings.EqualFold(firstCSVValue(p.SortOrder), "Ascending") ||
		(strings.TrimSpace(p.SortOrder) == "" && (sortKey == "sortname" || sortKey == "name"))
	sort.SliceStable(entries, func(i, j int) bool {
		if ascending {
			i, j = j, i
		}
		switch sortKey {
		case "sortname", "name":
			return strings.ToLower(entries[i].name) > strings.ToLower(entries[j].name)
		case "communityrating":
			return entries[i].rating > entries[j].rating
		}
		return entries[i].sortAt.After(entries[j].sortAt)
	})
	total := len(entries)
	paged := pageSlice(entries, p.StartIndex, p.Limit)

	var movieIDs []string
	var pageGroups []embySeriesGroup
	for _, en := range paged {
		if en.media != nil {
			movieIDs = append(movieIDs, en.media.ID)
		} else {
			pageGroups = append(pageGroups, *en.group)
		}
	}
	var pageMovies []model.Media
	if len(movieIDs) > 0 {
		if err := movieQ.Where("media.id IN ?", movieIDs).Find(&pageMovies).Error; err != nil {
			return nil, err
		}
	}
	moviePayloads, err := e.payloadsForDistinctMedia(ctx, pageMovies, p.UserID)
	if err != nil {
		return nil, err
	}
	payloadByID := make(map[string]map[string]any, len(moviePayloads))
	for _, item := range moviePayloads {
		if id, ok := item["Id"].(string); ok {
			payloadByID[id] = item
		}
	}

	seriesByID := make(map[string]map[string]any, len(pageGroups))
	if len(pageGroups) > 0 {
		pageGroups, err = e.mixedSeriesPage(ctx, episodes, pageGroups)
		if err != nil {
			return nil, err
		}
		for _, group := range pageGroups {
			// List rows must never populate the full episode cache used by playback.
			seriesByID[group.ID] = e.seriesCardPayload(group)
		}
	}
	artwork := e.artworkRefsForSeriesGroups(pageGroups)
	e.rememberArtworkRefs(artwork)
	items := make([]map[string]any, 0, len(paged))
	for _, en := range paged {
		var item map[string]any
		if en.media != nil {
			item = payloadByID[en.media.ID]
		} else {
			item = seriesByID[en.group.ID]
		}
		if item != nil {
			items = append(items, item)
		}
	}
	out := map[string]any{"Items": items, "TotalRecordCount": total, "StartIndex": p.StartIndex}
	if !p.catalogueFiltered() && e.cache != nil {
		e.cache.SetJSON(ctx, cacheKey, embyItemsCacheValue{
			Items:            items,
			TotalRecordCount: int64(total),
			StartIndex:       p.StartIndex,
			Artwork:          artwork,
		}, time.Duration(e.mediaCacheTTLSeconds())*time.Second)
	}
	return out, nil
}

func (e *EmbyService) libraryIsEpisodic(ctx context.Context, libraryID string) (bool, error) {
	if strings.TrimSpace(libraryID) == "" {
		return false, nil
	}
	// 走请求级缓存（若有），避免同一请求内对同一库重复查表。
	if typ, ok, err := e.payloadLibraryType(ctx, libraryID); err != nil {
		return false, err
	} else if ok {
		return embyLibraryTypeIsEpisodic(typ), nil
	}
	var count int64
	err := e.repo.DB.WithContext(ctx).Model(&model.Media{}).
		Where("library_id = ? AND (season_num > 0 OR episode_num > 0)", libraryID).
		Count(&count).Error
	return count > 0, err
}

func (e *EmbyService) mediaBelongsToEpisodicLibrary(ctx context.Context, m *model.Media) bool {
	if e == nil || m == nil || strings.TrimSpace(m.LibraryID) == "" {
		return false
	}
	typ, ok, err := e.payloadLibraryType(ctx, m.LibraryID)
	if err != nil || !ok {
		return false
	}
	return embyLibraryTypeIsEpisodic(typ)
}

func (e *EmbyService) mediaShouldBeEpisode(ctx context.Context, m *model.Media) bool {
	if m == nil || (m.SeasonNum <= 0 && m.EpisodeNum <= 0) {
		return false
	}
	if e.mediaBelongsToEpisodicLibrary(ctx, m) {
		return true
	}
	return embyMediaPathLooksEpisodic(m.Path)
}

func embyLibraryTypeIsEpisodic(typ string) bool {
	switch strings.ToLower(strings.TrimSpace(typ)) {
	case "tv", "anime", "variety":
		return true
	default:
		return false
	}
}

func (e *EmbyService) filterMovieItems(ctx context.Context, q *gorm.DB) *gorm.DB {
	return q.Where(embyMoviePredicate(e.episodicLibraryIDs(ctx)))
}

func (e *EmbyService) filterEpisodeItems(ctx context.Context, q *gorm.DB) *gorm.DB {
	return q.Where(embyEpisodePredicate(e.episodicLibraryIDs(ctx)))
}

// Share the same predicates between item lists and aggregate FILTER clauses.
func embyMoviePredicate(episodicIDs *gorm.DB) clause.Expr {
	paths, args := embyLikelyEpisodicPathSQL()
	excludeEpisodes := gorm.Expr("NOT ((media.season_num > 0 OR media.episode_num > 0) AND ("+paths+"))", args...)
	if episodicIDs == nil {
		return excludeEpisodes
	}
	return gorm.Expr("((media.season_num = 0 AND media.episode_num = 0) OR media.library_id NOT IN (?)) AND ?", episodicIDs, excludeEpisodes)
}

func embyEpisodePredicate(episodicIDs *gorm.DB) clause.Expr {
	return gorm.Expr("media.library_id IN (?) AND (media.season_num > 0 OR media.episode_num > 0)", episodicIDs)
}

func (e *EmbyService) episodicLibraryIDs(ctx context.Context) *gorm.DB {
	return e.repo.DB.WithContext(ctx).Model(&model.Library{}).Select("id").
		Where("LOWER(type) IN ?", []string{"tv", "anime", "variety"})
}

func filterLikelyEpisodicPathsFromMovieQuery(q *gorm.DB) *gorm.DB {
	return q.Where(embyMoviePredicate(nil))
}

// embyEpisodicPathExpr normalizes path separators before matching episode folders.
const embyEpisodicPathExpr = `LOWER(REPLACE(media.path, '\', '/'))`

func embyLikelyEpisodicPathSQL() (string, []any) {
	patterns := []string{
		"%/season %/%", "%/season.%/%", "%/season-%/%", "%/season_%/%",
		"%/s0%/%", "%/s1%/%", "%/s2%/%", "%/s3%/%", "%/s4%/%", "%/s5%/%", "%/s6%/%", "%/s7%/%", "%/s8%/%", "%/s9%/%",
		"%/special/%", "%/specials/%", "%/sp/%", "%/ova/%", "%/ovas/%", "%/oad/%", "%/oads/%", "%/ovd/%", "%/ovds/%", "%/ona/%", "%/onas/%", "%/extra/%", "%/extras/%", "%/bonus/%", "%/bonuses/%", "%/omake/%", "%/picture drama/%", "%/ncop/%", "%/nced/%",
		"%/电视剧/%", "%/剧集/%", "%/连续剧/%", "%/短剧/%", "%/国产剧/%", "%/国剧/%", "%/大陆剧/%", "%/华语剧/%", "%/国产电视剧/%", "%/大陆电视剧/%", "%/华语电视剧/%", "%/欧美剧/%", "%/欧美电视剧/%", "%/美剧/%", "%/英剧/%", "%/日韩剧/%", "%/日韩电视剧/%", "%/日剧/%", "%/韩剧/%", "%/港剧/%", "%/台剧/%", "%/港台剧/%", "%/泰剧/%",
		"%/日番/%", "%/国漫/%", "%/番剧/%", "%/动漫/%", "%/特别篇/%", "%/特別篇/%", "%/番外/%", "%/特典/%",
	}
	clauses := make([]string, 0, len(patterns))
	args := make([]any, 0, len(patterns))
	for _, pattern := range patterns {
		clauses = append(clauses, embyEpisodicPathExpr+" LIKE ?")
		args = append(args, pattern)
	}
	return strings.Join(clauses, " OR "), args
}

func embyMediaPathLooksEpisodic(path string) bool {
	normalized := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(path), "\\", "/"))
	if normalized == "" {
		return false
	}
	for _, marker := range []string{
		"/season ", "/season.", "/season-", "/season_", "/special/", "/specials/", "/sp/", "/ova/", "/ovas/", "/oad/", "/oads/", "/ovd/", "/ovds/", "/ona/", "/onas/", "/extra/", "/extras/", "/bonus/", "/bonuses/", "/omake/", "/picture drama/", "/ncop/", "/nced/",
		"/电视剧/", "/剧集/", "/连续剧/", "/短剧/", "/国产剧/", "/国剧/", "/大陆剧/", "/华语剧/", "/国产电视剧/", "/大陆电视剧/", "/华语电视剧/", "/欧美剧/", "/欧美电视剧/", "/美剧/", "/英剧/", "/日韩剧/", "/日韩电视剧/", "/日剧/", "/韩剧/", "/港剧/", "/台剧/", "/港台剧/", "/泰剧/",
		"/日番/", "/国漫/", "/番剧/", "/动漫/", "/特别篇/", "/特別篇/", "/番外/", "/特典/",
	} {
		if strings.Contains(normalized, marker) {
			return true
		}
	}
	for _, marker := range []string{"/s0", "/s1", "/s2", "/s3", "/s4", "/s5", "/s6", "/s7", "/s8", "/s9"} {
		if idx := strings.Index(normalized, marker); idx >= 0 {
			after := idx + len(marker)
			if after < len(normalized) && normalized[after] >= '0' && normalized[after] <= '9' {
				slash := after + 1
				if slash < len(normalized) && normalized[slash] == '/' {
					return true
				}
			}
		}
	}
	return false
}
