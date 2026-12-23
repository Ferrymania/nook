// Package service — Emby/Jellyfin compatibility shim.
//
// EmbyService produces JSON envelopes shaped like the most-consumed
// Emby-API endpoints so existing players (Infuse / Yamby / Hills /
// Senplayer / Kodi NextPVR extension / iOS native clients) can talk to
// Nook without a custom plugin.
//
// The shim is read-mostly: items, images, playback are fully covered;
// 播放进度上报 / 收藏切换 是写路径但走我们自己的 PlaybackHistory /
// Favorite 表，所以 Emby 客户端的"标记已看 / 收藏"也会反向同步到
// 我们自己的 React UI。
package service

import (
	"context"
	"regexp"
	"sync"
	"time"

	"github.com/Ferrymania/nook/internal/config"
	"github.com/Ferrymania/nook/internal/repository"
	"go.uber.org/zap"
	"golang.org/x/sync/singleflight"
)

// 用一个固定的 ServerId 字符串。Emby 客户端会缓存这个 id，第一次见到
// 该 id 后会把所有派生数据（cookie/收藏/历史）和它绑定。
const embyServerID = "nook-001"

// embyCompatVersion deliberately reports an Emby 4.x server. Official Emby
// clients reject Jellyfin-style 10.x identities as unsupported/too old during
// the login handshake, even when the API shape is compatible enough for us.
const embyCompatVersion = "4.8.10.0"

const (
	embyLocalAuthenticationProviderID = "Emby.Server.Implementations.LocalAuthenticationProvider" // #nosec G101 -- Emby provider identifier, not a credential.
	embyLocalPasswordResetProviderID  = "Emby.Server.Implementations.LocalPasswordResetProvider"  // #nosec G101 -- Emby provider identifier, not a credential.
)

// PlaybackDirectOnlySettingKey 控制「客户端直连解码」模式：开启后宿主机
// 不再提供转码，所有播放交给第三方客户端本地解码（direct play / 302 直链），
// 以释放宿主机 CPU 资源。
const PlaybackDirectOnlySettingKey = "playback.direct_only"

// EmbyService produces Emby-shaped JSON.
type EmbyService struct {
	cfg      *config.Config
	log      *zap.Logger
	repo     *repository.Container
	cache    *RuntimeCacheService
	subtitle *SubtitleService
	sessions *SessionTrackerService

	virtualMu      sync.RWMutex
	virtualSeries  map[string]embySeriesCacheEntry
	virtualSeasons map[string]embySeasonCacheEntry
	virtualArtwork map[string]embyArtworkCacheEntry

	visibilityMu       sync.RWMutex
	visibilityCache    map[string]embyVisibilityCacheEntry
	visibilityFlight   singleflight.Group
	visibilityRevision uint64

	libraryCoverMu    sync.Mutex
	libraryCoverCache map[string]embyArtworkCacheEntry

	catalogue catalogueIndexQueue

	peopleMu    sync.RWMutex
	peopleCache map[string]embyPeopleCacheEntry

	// latestFlight collapses the homepage stampede: clients request Latest
	// for every library at once, and a shared expiry used to rebuild each
	// library in parallel.
	latestFlight  singleflight.Group
	latestRefresh sync.Map
	countsFlight  singleflight.Group

	tmdb          *TMDbProvider
	personImageMu sync.RWMutex
	personImages  map[string]string

	// discovery 提供 NextUp / Similar / Genres 的候选集。它只选候选，
	// DTO 形状仍由本服务统一产出，避免同一部剧在不同接口上长得不一样。
	discovery *MediaDiscoveryService
}

// NewEmbyService is the constructor.
func NewEmbyService(cfg *config.Config, log *zap.Logger, repo *repository.Container) *EmbyService {
	return &EmbyService{cfg: cfg, log: log, repo: repo, catalogue: catalogueIndexQueue{wake: make(chan struct{}, 1)}}
}

// SetDiscovery 注入发现类查询服务（NextUp / Similar / Genres）。
func (e *EmbyService) SetDiscovery(discovery *MediaDiscoveryService) *EmbyService {
	if e != nil {
		e.discovery = discovery
	}
	return e
}

// discoveryService 返回发现服务；未注入时按需构造，保证 Emby 接口在任何
// 组装顺序下都不会因为缺少注入而返回空结果。
func (e *EmbyService) discoveryService() *MediaDiscoveryService {
	if e == nil {
		return nil
	}
	if e.discovery == nil {
		e.discovery = NewMediaDiscoveryService(e.log, e.repo)
	}
	return e.discovery
}

// SetTMDbProvider wires the TMDb client used for detail-time cast/crew lookup.
func (e *EmbyService) SetTMDbProvider(tmdb *TMDbProvider) *EmbyService {
	if e != nil {
		e.tmdb = tmdb
	}
	return e
}

func (e *EmbyService) SetRuntimeCache(cache *RuntimeCacheService) *EmbyService {
	if e != nil {
		e.cache = cache
	}
	return e
}

// SetSubtitleService wires the external-subtitle discovery service into the
// Emby shim so MediaStreams can advertise sideloaded subtitle tracks. It is
// nil-safe: when subtitle is nil, mediaStreams simply emits no subtitle
// streams and keeps the pre-existing Video/Audio behaviour.
func (e *EmbyService) SetSubtitleService(subtitle *SubtitleService) *EmbyService {
	if e != nil {
		e.subtitle = subtitle
	}
	return e
}

// ─── Items ───────────────────────────────────────────────────────────────────

// ItemsParams 是 /Items 与 /Users/{uid}/Items 共用的查询参数。
type ItemsParams struct {
	EmbyCatalogueFilter
	UserID              string
	ParentID            string
	IDs                 []string
	SearchTerm          string
	AnyProviderIDEquals string
	IncludeItemTypes    []string
	Filters             []string
	Recursive           bool
	SortBy              string
	SortOrder           string
	Limit               int
	StartIndex          int
	// SeasonIndex 对应客户端的 Season / SeasonIndex 查询参数（季序号，0 为特别篇）。
	// nil 表示不按季过滤；非 nil 时只返回该季的剧集。客户端普遍用季序号而不是
	// 虚拟季 ID 请求剧集，缺了它 /Shows/{id}/Episodes?Season=N 会返回整部剧。
	SeasonIndex *int
}

const (
	embyVirtualSeriesPrefix = "msgo-series-"
	embyVirtualSeasonPrefix = "msgo-season-"
	embyVirtualCacheTTL     = 10 * time.Minute
	embyPeopleCacheTTL      = 6 * time.Hour
	embyPeopleEmptyCacheTTL = 15 * time.Minute
	embyVisibilityCacheTTL  = 30 * time.Second
	embySeriesGroupingLimit = maxMediaSearchLimit
	// Virtual artwork used to be wiped entirely once the in-memory map crossed
	// a few thousand entries. A homepage refresh asks Latest for every library
	// at once, so that wipe dropped the series the client was about to paint.
	// Caps are sized for that fan-out; overflow evicts the oldest entries only.
	embyVirtualSeriesCap  = 8000
	embyVirtualSeasonCap  = 16000
	embyVirtualArtworkCap = 24000
	// Clients that already cached the 1x1 placeholder treat a stable tag as
	// immutable. Virtual ids are the ones that served that placeholder, so
	// only those tags get a suffix that forces a refetch.
	embyVirtualPrimaryTagSuffix  = "-p2"
	embyVirtualBackdropTagSuffix = "-bd2"
)

var (
	embySeasonDirRE    = regexp.MustCompile(`(?i)^(season[\s._-]*\d+|s\d+|specials?|sp|ovas?|oads?|ovds?|onas?|extras?|bonus(?:es)?|omake|picture[\s._-]*drama|ncop|nced|第\s*[0-9一二三四五六七八九十百零两]+\s*季|特别篇|特別篇|番外|特典|画像特典)$`)
	embySeasonSuffixRE = regexp.MustCompile(`(?i)(?:[\s._-]+(?:season[\s._-]*\d+|s\d+|第\s*[0-9一二三四五六七八九十百零两]+\s*季|specials?|sp|ovas?|oads?|ovds?|onas?|extras?|bonus(?:es)?|omake|picture[\s._-]*drama|ncop|nced|特别篇|特別篇|番外|特典|画像特典)|\s*第\s*[0-9一二三四五六七八九十百零两]+\s*季)\s*$`)
	embyYearSuffixRE   = regexp.MustCompile(`\s*[\(（\[]\d{4}[\)）\]]\s*$`)
	embyEpisodeTitleRE = regexp.MustCompile(`(?i)\s*[-_ ]*s\d{1,2}e\d{1,3}.*$`)
)

type embyVisibilityCacheEntry struct {
	visibility MediaVisibility
	admin      bool
	expiresAt  time.Time
}

// embyPeopleCacheEntry avoids re-statting/decoding the same NFO for every
// list refresh. TV clients commonly request the same posters/items repeatedly.
type embyPeopleCacheEntry struct {
	people    []map[string]any
	expiresAt time.Time
}

// Items paginates media in Emby's hierarchy. Episodic libraries are exposed as
// Series -> Season -> Episode so Infuse/Vidhub/SenPlayer stop treating every
// episode as a separate movie card.
func (e *EmbyService) Items(ctx context.Context, p ItemsParams) (map[string]any, error) {
	ctx = WithContentRatingPolicy(ctx, e.mediaVisibility(ctx, p.UserID).ContentRatingPolicy)
	if len(p.IncludeItemTypes) == 1 && containsItemType(p.IncludeItemTypes, "Person") {
		return e.Persons(ctx, p)
	}
	p.StartIndex = max(0, p.StartIndex)
	if p.Limit <= 0 || p.Limit > 500 {
		p.Limit = 50
	}
	if embyIsPersonID(p.ParentID) {
		if len(p.PersonIDs) > 0 && !containsItemType(p.PersonIDs, p.ParentID) {
			return emptyItemsEnvelope(max(0, p.StartIndex)), nil
		}
		p.PersonIDs = []string{p.ParentID}
		p.ParentID = ""
	}
	if err := e.resolvePersonFilter(ctx, &p); err != nil {
		return nil, err
	}
	out, err := e.items(ctx, p)
	if err != nil {
		return nil, err
	}
	if p.isMixedPersonSearch() {
		out, err = e.withPersonSearchResults(ctx, p, out)
		if err != nil {
			return nil, err
		}
	}
	return e.withUserDataEnvelope(ctx, p.UserID, out)
}

func (e *EmbyService) items(ctx context.Context, p ItemsParams) (map[string]any, error) {
	if IsEmbyMovieCollection(p.ParentID) {
		return e.collectionMembers(ctx, p)
	}
	if p.ParentID == EmbyCollectionsFolderID || (containsItemType(p.IncludeItemTypes, "BoxSet") && !containsSupportedEmbyItemType(p.IncludeItemTypes)) {
		return e.collectionList(ctx, p)
	}
	if id, ok := DecodeEmbyPlaylistID(p.ParentID); ok {
		return e.PlaylistItems(ctx, id, p)
	}
	if p.ParentID == EmbyPlaylistsFolderID || (containsItemType(p.IncludeItemTypes, "Playlist") && !containsSupportedEmbyItemType(p.IncludeItemTypes)) {
		if p.AnyProviderIDEquals != "" || p.catalogueFiltered() {
			return emptyItemsEnvelope(p.StartIndex), nil
		}
		return e.playlistList(ctx, p)
	}
	if len(p.IncludeItemTypes) > 0 && !containsSupportedEmbyItemType(p.IncludeItemTypes) {
		return emptyItemsEnvelope(p.StartIndex), nil
	}

	if containsEmbyFilter(p.Filters, "IsResumable") {
		return e.resumableItems(ctx, p)
	}
	if containsEmbyFilter(p.Filters, "IsFavorite") {
		return e.favoriteItems(ctx, p)
	}

	if len(p.IDs) > 0 {
		providerIDs := parseEmbyProviderIDFilter(p.AnyProviderIDEquals)
		items := make([]map[string]any, 0, len(p.IDs))
		for _, id := range p.IDs {
			item, err := e.item(ctx, id, p.UserID)
			if err != nil {
				return nil, err
			}
			if item != nil && providerIDs.matchesItem(item) && p.matchesItem(item) {
				items = append(items, item)
			}
		}
		return map[string]any{"Items": items, "TotalRecordCount": len(items), "StartIndex": 0}, nil
	}

	if containsOnlyFolderItemTypes(p.IncludeItemTypes) {
		if p.AnyProviderIDEquals != "" || p.catalogueFiltered() {
			return emptyItemsEnvelope(p.StartIndex), nil
		}
		if p.ParentID == "" {
			return e.Views(ctx, p.UserID)
		}
		if episodic, err := e.libraryIsEpisodic(ctx, p.ParentID); err != nil {
			return nil, err
		} else if episodic {
			return e.seriesItemsForLibrary(ctx, p.ParentID, p)
		}
		return map[string]any{"Items": []map[string]any{}, "TotalRecordCount": 0, "StartIndex": p.StartIndex}, nil
	}

	if p.ParentID == "" && p.SearchTerm == "" && p.AnyProviderIDEquals == "" && !p.catalogueFiltered() && !p.Recursive && len(p.IncludeItemTypes) == 0 && len(p.Filters) == 0 {
		return e.Views(ctx, p.UserID)
	}

	if season, ok, err := e.findSeasonGroup(ctx, p.ParentID, p.UserID); err != nil {
		return nil, err
	} else if ok {
		return e.episodeItems(ctx, season.Episodes, p)
	}

	if series, ok, err := e.findSeriesGroup(ctx, p.ParentID, p.UserID); err != nil {
		return nil, err
	} else if ok {
		if p.Recursive || containsItemType(p.IncludeItemTypes, "Episode") {
			return e.episodeItems(ctx, series.Episodes, p)
		}
		if p.AnyProviderIDEquals != "" || !p.matchesSeries(series) {
			return emptyItemsEnvelope(p.StartIndex), nil
		}
		seasons := e.seasonsForSeries(series)
		items := make([]map[string]any, 0, len(seasons))
		for _, season := range pageSlice(seasons, p.StartIndex, p.Limit) {
			items = append(items, e.seasonPayload(season))
		}
		return map[string]any{"Items": items, "TotalRecordCount": len(seasons), "StartIndex": p.StartIndex}, nil
	}

	if p.ParentID != "" {
		if episodic, err := e.libraryIsEpisodic(ctx, p.ParentID); err != nil {
			return nil, err
		} else if episodic && !p.Recursive && !containsItemType(p.IncludeItemTypes, "Episode") {
			return e.seriesItemsForLibrary(ctx, p.ParentID, p)
		}
	}

	if p.catalogueFiltered() && p.ParentID == "" && len(p.IncludeItemTypes) == 0 {
		p.IncludeItemTypes = []string{"Movie", "Series"}
	}

	if containsItemType(p.IncludeItemTypes, "Series") && !containsItemType(p.IncludeItemTypes, "Episode") {
		if containsItemType(p.IncludeItemTypes, "Movie") || containsItemType(p.IncludeItemTypes, "Video") {
			return e.movieLibraryItems(ctx, p)
		}
		return e.seriesItemsForLibrary(ctx, p.ParentID, p)
	}

	// 电影库的「常规浏览」(未指定 IncludeItemTypes): 电影库里偶尔混入按
	// Season/SxxE 结构整理的内容(如整合成剧集的剧场版 / 合集动画)。这些行若按
	// 散装单集(Episode)漏出,在 Infuse/yamby 等客户端表现为「整部剧被拆成一堆
	// 单集卡片」。方案 B: 把它们按整剧聚成 Series 卡片,与真正的电影(Movie)并列
	// 展示在同一电影库视图。仅在该电影库确实含此类内容时才走此分支,普通电影库
	// 仍走 mediaItems(保留其缓存 / 版本合并逻辑)。
	if p.ParentID != "" && !p.Recursive && len(p.IncludeItemTypes) == 0 {
		if episodic, err := e.libraryIsEpisodic(ctx, p.ParentID); err == nil && !episodic {
			if has, err := e.movieLibraryHasEpisodicContent(ctx, p.ParentID); err == nil && has {
				return e.movieLibraryItems(ctx, p)
			}
		}
	}
	return e.mediaItems(ctx, p)
}
