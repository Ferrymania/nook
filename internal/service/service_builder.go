package service

import (
	"context"

	"strings"
	"time"

	"go.uber.org/zap"

	"github.com/Ferrymania/nook/internal/config"
	"github.com/Ferrymania/nook/internal/helper"

	"github.com/Ferrymania/nook/internal/repository"
)

type serviceContainerBuilder struct {
	cfg     *config.Config
	log     *zap.Logger
	repos   *repository.Container
	version string
	c       *Container
}

func normalizeBuildVersion(version string) string {
	version = strings.TrimSpace(version)
	if version == "" {
		return "dev"
	}
	return version
}

func newServiceContainer(cfg *config.Config, log *zap.Logger, repos *repository.Container, version string) *Container {
	settings := ApplyRuntimeSettings(context.Background(), cfg, repos, log)

	builder := &serviceContainerBuilder{
		cfg:     cfg,
		log:     log,
		repos:   repos,
		version: normalizeBuildVersion(version),
		c: &Container{
			Version: normalizeBuildVersion(version),
			Cfg:     cfg,
			Log:     log,
			Repo:    repos,
		},
	}
	builder.startRealtimeServices()
	builder.initProviderServices()
	builder.initContentServices()
	builder.initAccessAndStorageServices()
	builder.initIdentityServices()
	for _, setting := range settings {
		builder.c.Sessions.ApplyPlaybackLimit(setting.Key, setting.Value)
	}
	// Telegram 在 initIdentityServices 里构建，这里把失败告警接到任务状态机上。
	builder.wireTaskNotifications()
	builder.initImageProxy()
	builder.attachRuntimeContext()
	return builder.c
}

// wireTaskNotifications 把任务失败通知接到 Telegram。必须在 Tasks 与 Telegram
// 都已构建之后调用：早于两者其一会静默漏接。
func (b *serviceContainerBuilder) wireTaskNotifications() {
	if b.c.Tasks == nil || b.c.Telegram == nil {
		return
	}
	b.c.Tasks.SetFailureNotifier(b.c.Telegram.SendToAdmin)
}

func (b *serviceContainerBuilder) startRealtimeServices() {
	b.c.WSHub = NewHub(b.log)
	notify := b.c.WSHub.notifyQueueChange
	b.repos.ScrapeTask.OnChange = notify
	b.repos.SegmentTask.OnChange = notify
	b.repos.StrmDownload.OnChange = notify
	b.repos.StrmUpload.OnChange = notify
	helper.Go(b.log, "ws.hub", b.c.WSHub.Run)
	b.c.Tasks = NewTaskTrackerService(b.log, b.c.WSHub)
	b.c.ReleaseCheck = NewReleaseCheckService(b.version)
	b.c.Diagnostics = NewDiagnosticsService()
}

func (b *serviceContainerBuilder) initProviderServices() {
	b.c.FFprobe = NewFFprobeService(b.cfg, b.log)
	b.c.Cache = NewRuntimeCacheService(b.cfg)

	b.c.Crypto = NewCryptoService(b.cfg.Secrets.JWTSecret, b.log)
	b.c.APIConfig = NewAPIConfigService(b.log, b.repos, b.c.Crypto)
	b.c.APIConfig.deploymentKeys = map[string]bool{
		"tmdb":    strings.TrimSpace(b.cfg.Secrets.TMDbAPIKey) != "",
		"thetvdb": strings.TrimSpace(b.cfg.Secrets.TheTVDBAPIKey) != "",
		"fanart":  strings.TrimSpace(b.cfg.Secrets.FanartAPIKey) != "",
	}
	b.c.TMDb = NewTMDbProvider(b.cfg, b.log, b.c.APIConfig)
	b.c.Bangumi = NewBangumiProvider(b.cfg, b.log)
	b.c.TheTVDB = NewTheTVDBProvider(b.cfg, b.log)
	b.c.Fanart = NewFanartProvider(b.cfg, b.log)
	b.c.Bangumi.apiConfig = b.c.APIConfig
	b.c.TheTVDB.apiConfig = b.c.APIConfig
	b.c.Fanart.apiConfig = b.c.APIConfig
	b.c.Danmaku = NewDanmakuService(b.log, b.repos)

	b.c.Scraper = NewScraperService(
		b.cfg, b.log, b.repos,
		b.c.TMDb, b.c.Bangumi, b.c.TheTVDB, b.c.Fanart,
		b.c.WSHub,
	)
	b.c.Scraper.SetRuntimeCache(b.c.Cache)
	b.c.APIConfig.onChange = b.c.Scraper.lookupCache.clear
}

// Scan callbacks run after commit, including for batched writes.
func (c *Container) onMediaScanned(ids []string, force bool) {
	c.Emby.catalogue.enqueue(ids, force)
	signalTelegramWorker(c.Telegram.mediaWake)
}

func (b *serviceContainerBuilder) initContentServices() {
	b.c.Transcoder = NewTranscoderService(b.cfg, b.log, b.repos, b.c.WSHub)
	b.c.Scan = NewScannerService(b.cfg, b.log, b.repos, b.c.WSHub, b.c.FFprobe, b.c.Scraper)
	b.c.Scan.SetRuntimeCache(b.c.Cache)
	b.c.Watcher = NewWatcherService(b.log, b.repos, b.c.Scan)
	b.c.NFO = NewNFOService(b.log, b.repos)
	b.c.Storage = NewStorageService(b.log, b.repos)
	b.c.Emby = NewEmbyService(b.cfg, b.log, b.repos).SetTMDbProvider(b.c.TMDb)
	b.c.Scan.onCatalogueChange = b.c.onMediaScanned
	b.c.Scraper.onCatalogueChange = b.c.Emby.catalogue.enqueue
	b.c.Scraper.onSeriesMetadataChanged = b.c.Emby.invalidateSeriesMetadata
	// 发现类查询（NextUp / Similar / Genres）：Emby 兼容层与媒体库筛选共用。
	b.c.Discovery = NewMediaDiscoveryService(b.log, b.repos)
	b.c.Emby.SetDiscovery(b.c.Discovery)
	b.c.Backup = NewBackupService(b.cfg, b.log, b.repos.DB)
	b.c.Media = NewMediaService(b.cfg, b.log, b.repos).SetRuntimeCache(b.c.Cache)
	b.c.Stream = NewStreamService(b.cfg, b.log, b.repos, b.c.Transcoder)
	b.c.Playback = NewPlaybackService(b.log, b.repos)
	// 片头/片尾片段：播放时按需向 TheIntroDB 补齐并落库，供下次直接命中。
	b.c.Segments = NewMediaSegmentService(b.log, b.repos).SetIntroDB(NewIntroDBService(b.log))
	b.c.Subtitle = NewSubtitleService(b.cfg, b.log, b.repos)
	b.c.Profile = NewProfileService(b.log, b.repos)
	b.c.Audit = NewAuditService(b.log, b.repos)
	b.c.Strm = NewStrmService(b.cfg, b.log, b.repos, b.c.Crypto)
	b.c.Strm.load115APIRate(context.Background())
	b.c.Cloud115 = NewCloud115PlaybackService(b.cfg, b.log, b.repos, b.c.Strm)
	// 本地 HLS 档位的可用性取决于 ffmpeg 是否可用；未注入时按不可用处理。
	b.c.Cloud115.SetTranscoder(b.c.Transcoder)
	// 检查镜像内置或管理员配置的 ffmpeg/ffprobe。
	b.c.FFTools = NewFFmpegToolsService(b.cfg)
	// 弹幕 hash 识别需要把 strm 指向解析成可拉取的直链/本地路径。
	b.c.Danmaku.SetStrmResolver(b.c.Strm.ResolvePlay)
	// STRM 直连失败后的 HLS 转码：把 .strm 解析成 ffmpeg 可读取的本地路径或 HTTP 直链。
	b.c.Transcoder.SetStrmPlayTargetResolver(b.c.Strm.ResolvePlayTarget)
	b.c.Transcoder.SetProbe(b.c.FFprobe)
	b.c.Subtitle.SetStrmPlayTargetResolver(b.c.Strm.ResolvePlayTarget)
	// 入库、刮削、播放上报和手动探测共用去重及远程并发限制。
	b.c.MediaProbe = NewMediaProbeService(b.log, b.repos, b.c.FFprobe).
		SetPlayTargetResolver(b.c.Strm.ResolvePlayTargetWithUA).
		SetRuntimeCache(b.c.Cache)
	b.c.Scan.onNewMediaProbe = b.c.MediaProbe.enqueueScanProbe
	b.c.Scraper.SetMediaProbe(b.c.MediaProbe)
	b.c.Stream.SetMediaProbe(b.c.MediaProbe)
	// 网页与兼容客户端共用换链和原画代理能力，由全局播放设置决定传输方式。
	b.c.Stream.SetStrmPlayTargetResolver(b.c.Strm.ResolvePlayTargetWithUA).
		SetStrmMediaProxy(b.c.Strm.ProxyMediaDirect)
}

func (b *serviceContainerBuilder) initAccessAndStorageServices() {
	b.c.Permissions = NewPermissionService(b.log, b.repos)
	b.c.Database = NewDatabaseAdminService(b.cfg, b.repos.DB)
	b.c.Emby.SetRuntimeCache(b.c.Cache)
	b.c.Emby.SetSubtitleService(b.c.Subtitle)
	b.c.Emby.SetDiscovery(b.c.Discovery)
	b.c.Scheduler = NewSchedulerService(
		b.log, b.repos, b.c.Transcoder,
		b.c.WSHub, b.cfg.Cache.CacheDir,
	)
	b.c.Scheduler.SetTaskTracker(b.c.Tasks)
	b.c.Scheduler.SetSegments(b.c.Segments)
	b.c.Scheduler.SetImageCachePolicyProvider(func() ImageCachePolicy {
		if b.cfg == nil {
			return ImageCachePolicy{}
		}
		policy := ImageCachePolicy{
			TotalBytes: int64(b.cfg.Cache.ImagesMaxSizeMB) * 1024 * 1024,
		}
		if b.cfg.Cache.ImagesOriginalsMaxSizeMB > 0 {
			policy.OriginalsBytes = int64(b.cfg.Cache.ImagesOriginalsMaxSizeMB) * 1024 * 1024
		}
		if b.cfg.Cache.ImagesOriginalsTTLHours > 0 {
			policy.OriginalsAge = time.Duration(b.cfg.Cache.ImagesOriginalsTTLHours) * time.Hour
		}
		return policy
	})
}

func (b *serviceContainerBuilder) initIdentityServices() {
	b.c.Token = NewTokenService(b.cfg, b.log, b.repos)
	b.c.Scheduler.tokens = b.c.Token
	b.c.Auth = NewAuthService(b.cfg, b.log, b.repos, b.c.Token, b.c.Permissions)
	b.c.Sessions = NewSessionTrackerService(b.log)
	b.c.Emby.sessions = b.c.Sessions
	b.c.Stream.sessions = b.c.Sessions
	b.c.Stream.strm = b.c.Strm
	b.c.Sessions.playbackProbes = b.c.MediaProbe.playbackProbes
	b.c.Device = NewDeviceService(b.log, b.repos)
	b.c.Device.SetSessionTracker(b.c.Sessions)
	// Telegram 仅供管理员查看站点状态、接收运维通知和控制同步。
	b.c.Telegram = NewTelegramService(b.log, b.repos)
	b.c.Telegram.SetStrmService(b.c.Strm)
	b.c.Telegram.SetSessionTracker(b.c.Sessions)
	b.c.Device.SetAdminNotifier(b.c.Telegram.SendToAdmin)
	b.c.ApiConfig = NewApiConfigService(b.cfg, b.log, b.repos, b.c.Crypto)
}

func (b *serviceContainerBuilder) initImageProxy() {
	b.c.ImageProxy = NewImageProxy(b.cfg, b.log)
	b.c.ImageProxy.SetLibraryRootsProvider(b.libraryRoots)
	b.c.Scan.SetImageProxy(b.c.ImageProxy)
	b.c.Scraper.SetImageProxy(b.c.ImageProxy)
	if b.c.Telegram != nil && b.c.Emby != nil {
		b.c.Telegram.SetMediaNotificationSources(b.c.ImageProxy, b.c.Emby.resolveMediaPeople)
	}
}

func (b *serviceContainerBuilder) libraryRoots() []string {
	libs, err := b.repos.Library.List(context.Background())
	if err != nil {
		return nil
	}
	roots := make([]string, 0, len(libs))
	for _, l := range libs {
		if len(l.Roots) > 0 {
			for _, root := range l.Roots {
				if !root.Enabled || strings.TrimSpace(root.Path) == "" {
					continue
				}
				roots = append(roots, resolveMappedDestinationPath(root.Path))
			}
			continue
		}
		if strings.TrimSpace(l.Path) != "" {
			roots = append(roots, resolveMappedDestinationPath(l.Path))
		}
	}
	return roots
}

func (b *serviceContainerBuilder) attachRuntimeContext() {
	b.c.stopCtx, b.c.stopCancel = context.WithCancel(context.Background())
}
