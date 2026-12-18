package service

import (
	"context"
	"sync"
	"time"

	"go.uber.org/zap"
	"golang.org/x/sync/singleflight"

	"github.com/Ferrymania/nook/internal/config"
	"github.com/Ferrymania/nook/internal/model"
	"github.com/Ferrymania/nook/internal/repository"
)

// ScraperService coordinates metadata enrichment across providers.
type ScraperService struct {
	cfg     *config.Config
	log     *zap.Logger
	repo    *repository.Container
	tmdb    *TMDbProvider
	bangumi *BangumiProvider
	thetvdb *TheTVDBProvider
	fanart  *FanartProvider
	hub     *Hub
	cache   *RuntimeCacheService
	images  *ImageProxy
	probe   *MediaProbeService

	queueWake chan struct{}
	// Serialize admission and cancellation, never network requests or matching.
	queueMu       sync.Mutex
	manualRunning map[string]context.CancelFunc
	manualLookup  singleflight.Group
	seasonLookup  singleflight.Group

	// Caches provider-chain results keyed by media kind/query/year. Per-instance
	// so services with different provider config never share results.
	lookupCache  *scrapeLookupCache
	paceMu       sync.Mutex
	nextScrapeAt time.Time

	// Serializes final sidecar replacement. Windows cannot rename over an
	// existing file, and concurrent scrapes can target the same sidecar.
	artworkWriteMu          sync.Mutex
	sharedArtworkMu         sync.Mutex
	onCatalogueChange       func([]string, bool)
	onSeriesMetadataChanged func()
}

// NewScraperService is the constructor.
func NewScraperService(
	cfg *config.Config,
	log *zap.Logger,
	repo *repository.Container,
	tmdb *TMDbProvider,
	bangumi *BangumiProvider,
	thetvdb *TheTVDBProvider,
	fanart *FanartProvider,
	hub *Hub,
) *ScraperService {
	return &ScraperService{
		cfg: cfg, log: log, repo: repo,
		tmdb: tmdb, bangumi: bangumi, thetvdb: thetvdb, fanart: fanart, hub: hub,
		queueWake:   make(chan struct{}, 1),
		lookupCache: newScrapeLookupCache(),
	}
}

func (s *ScraperService) SetRuntimeCache(cache *RuntimeCacheService) *ScraperService {
	if s != nil {
		s.cache = cache
	}
	return s
}

func (s *ScraperService) SetImageProxy(images *ImageProxy) *ScraperService {
	if s != nil {
		s.images = images
	}
	return s
}

func (s *ScraperService) SetMediaProbe(probe *MediaProbeService) *ScraperService {
	if s != nil {
		s.probe = probe
	}
	return s
}

var tmdbDetailsTimeout = 8 * time.Second

const (
	defaultScrapeDelayMinMS = 250
	defaultScrapeDelayMaxMS = 500
	maxScrapeDelayMS        = 5 * 60 * 1000
)

// AnyEnabled reports whether at least one provider can run.
func (s *ScraperService) AnyEnabled() bool {
	if s.tmdb != nil && s.tmdb.Enabled() {
		return true
	}
	if s.bangumi != nil && s.bangumi.Enabled() {
		return true
	}
	if s.thetvdb != nil && s.thetvdb.Enabled() {
		return true
	}
	return false
}

// determineMediaType returns "tv" for TV shows and "movie" for movies.
// It uses the library type as the primary signal.
func (s *ScraperService) determineMediaType(lib *model.Library, match *Match) string {
	return s.determineMediaTypeForMedia(lib, nil, match)
}

func (s *ScraperService) determineMediaTypeForMedia(lib *model.Library, media *model.Media, match *Match) string {
	if match != nil {
		switch normalizeMetadataMediaType(match.MediaType) {
		case "tv", "anime", "variety":
			return "tv"
		case "movie":
			return "movie"
		}
	}
	if media != nil && mediaIsEpisodic(media, lib) {
		return "tv"
	}
	if lib != nil {
		switch lib.Type {
		case "tv", "anime", "variety", "show", "shows":
			return "tv"
		}
	}
	// Fallback: if Bangumi ID is present, treat as TV/anime.
	if match != nil && match.BangumiID > 0 {
		return "tv"
	}
	return "movie"
}
