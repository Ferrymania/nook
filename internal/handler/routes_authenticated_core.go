package handler

import (
	"github.com/gin-gonic/gin"

	"github.com/Ferrymania/nook/internal/middleware"
	"github.com/Ferrymania/nook/internal/service"
)

func registerAuthedUserAndLicenseRoutes(authed *gin.RouterGroup, svc *service.Container) {
	authed.GET("/me", meHandler(svc))
	authed.PATCH("/me", updateProfileHandler(svc))
	authed.GET("/me/avatar", profileAvatarHandler(svc))
	authed.POST("/me/avatar", saveProfileAvatarHandler(svc, false))
	authed.DELETE("/me/avatar", saveProfileAvatarHandler(svc, true))
	authed.GET("/me/playback-settings", getPlaybackSettingsHandler(svc))
	authed.PUT("/me/playback-settings", updatePlaybackSettingsHandler(svc))
	authed.GET("/me/playback-settings/libraries", playbackSettingsLibrariesHandler(svc))
	authed.GET("/me/pinned-libraries", getPinnedLibrariesHandler(svc))
	authed.PUT("/me/pinned-libraries", setPinnedLibrariesHandler(svc))
	authed.POST("/me/password", changePasswordHandler(svc))
	authed.POST("/me/logout", logoutHandler(svc))

	// 设备管理：路由挂在 /me 下，用户 ID 一律取自会话，天然只能管自己的设备。
	authed.GET("/me/devices", myDevicesHandler(svc))
	authed.POST("/me/devices/kick-all", myKickAllDevicesHandler(svc))
	authed.POST("/me/devices/:deviceID/kick", myKickDeviceHandler(svc))

	authed.GET("/auth/permissions", getMyPermissionsHandler(svc))
}

func registerAuthedLibraryRoutes(authed *gin.RouterGroup, svc *service.Container) {
	authed.GET("/libraries", listLibrariesHandler(svc))
	authed.POST("/libraries", middleware.AdminRequired(), createLibraryHandler(svc))
	authed.GET("/libraries/scrape-defaults", middleware.AdminRequired(), defaultLibraryScrapeSettingsHandler(svc))
	authed.GET("/libraries/:id", getLibraryHandler(svc))
	authed.PATCH("/libraries/:id", middleware.AdminRequired(), updateLibraryHandler(svc))
	authed.GET("/libraries/:id/scrape-settings", middleware.AdminRequired(), libraryScrapeSettingsHandler(svc))
	authed.PUT("/libraries/:id/scrape-settings", middleware.AdminRequired(), saveLibraryScrapeSettingsHandler(svc))
	authed.PUT("/libraries/reorder", middleware.AdminRequired(), reorderLibrariesHandler(svc))
	authed.DELETE("/libraries/:id", middleware.AdminRequired(), deleteLibraryHandler(svc))
	authed.GET("/libraries/:id/roots", middleware.AdminRequired(), listLibraryRootsHandler(svc))
	authed.POST("/libraries/:id/roots", middleware.AdminRequired(), createLibraryRootHandler(svc))
	authed.PATCH("/libraries/:id/roots/:root_id", middleware.AdminRequired(), updateLibraryRootHandler(svc))
	authed.POST("/libraries/:id/roots/:root_id/preview-path", middleware.AdminRequired(), previewLibraryRootPathHandler(svc))
	authed.DELETE("/libraries/:id/roots/:root_id", middleware.AdminRequired(), deleteLibraryRootHandler(svc))
	authed.POST("/libraries/:id/roots/:root_id/scan", middleware.AdminRequired(), scanLibraryRootHandler(svc))
	authed.GET("/libraries/:id/scan-status", middleware.AdminRequired(), libraryScanStatusHandler(svc))
	authed.GET("/libraries/:id/scrape-status", middleware.AdminRequired(), libraryScrapeStatusHandler(svc))
	authed.POST("/libraries/:id/scan", middleware.AdminRequired(), scanLibraryHandler(svc))
	authed.POST("/libraries/:id/scrape", middleware.AdminRequired(), scrapeLibraryHandler(svc))

	authed.GET("/libraries/:id/media", listMediaHandler(svc))
	authed.GET("/libraries/:id/collections", listLibraryCollectionsHandler(svc))
	authed.GET("/libraries/:id/collections/:collection_id", getLibraryCollectionHandler(svc))
	authed.POST("/libraries/:id/collections", middleware.AdminRequired(), saveLibraryCollectionHandler(svc))
	authed.POST("/libraries/:id/collections/:collection_id/items", middleware.AdminRequired(), saveLibraryCollectionHandler(svc))
	authed.GET("/libraries/:id/facets", libraryFacetsHandler(svc))
	authed.GET("/libraries/:id/random", libraryRandomHandler(svc))
	authed.GET("/libraries/:id/series", listLibrarySeriesHandler(svc))
	authed.GET("/libraries/:id/series/episodes", listLibrarySeriesEpisodesHandler(svc))
	authed.GET("/libraries/:id/seasons", listSeasonsHandler(svc))
}

func registerAuthedMediaRoutes(authed *gin.RouterGroup, svc *service.Container) {
	authed.GET("/media/:id", getMediaHandler(svc))
	authed.GET("/media/:id/episodes", listMediaEpisodesHandler(svc))
	authed.GET("/media/:id/playback", mediaPlaybackInfoHandler(svc))
	authed.POST("/media/:id/transcode", mediaTranscodeHandler(svc))
	authed.GET("/media", searchMediaHandler(svc))
	authed.PATCH("/media/:id/metadata", middleware.AdminRequired(), updateMediaMetadataHandler(svc))
	authed.POST("/media/:id/scrape", middleware.AdminRequired(), scrapeOneHandler(svc))
	authed.GET("/media/:id/scrape/search", middleware.AdminRequired(), manualScrapeSearchHandler(svc))
	authed.POST("/media/:id/scrape/apply", middleware.AdminRequired(), manualScrapeApplyOneHandler(svc))
	authed.POST("/media/scrape/apply", middleware.AdminRequired(), manualScrapeApplyBatchHandler(svc))
	authed.POST("/media/:id/probe", middleware.AdminRequired(), reprobeHandler(svc))
	authed.POST("/media/:id/segments/query", middleware.AdminRequired(), queryMediaSegmentsHandler(svc))
	authed.DELETE("/media/:id", middleware.AdminRequired(), deleteMediaHandler(svc))
	authed.POST("/media/remote-delete/preview", middleware.AdminRequired(), remoteMediaDeleteHandler(svc, true))
	authed.POST("/media/remote-delete", middleware.AdminRequired(), remoteMediaDeleteHandler(svc, false))
	authed.GET("/media/:id/subtitles", listSubtitlesHandler(svc))
	authed.GET("/subtitles/:id", serveSubtitleHandler(svc))
	authed.GET("/subtitles/:id/ass", serveASSSubtitleHandler(svc))
	authed.POST("/media/:id/nfo", middleware.AdminRequired(), exportNFOHandler(svc))
	authed.POST("/libraries/:id/nfo", middleware.AdminRequired(), exportLibraryNFOHandler(svc))
}

func registerAuthedPlaybackAndProxyRoutes(authed *gin.RouterGroup, svc *service.Container) {
	authed.GET("/stream/:id", streamHandler(svc))
	authed.HEAD("/stream/:id", streamHandler(svc))
	authed.GET("/hls/:id/index.m3u8", hlsPlaylistHandler(svc))
	authed.GET("/hls/:id/:seg", hlsSegmentHandler(svc))
	authed.DELETE("/hls/:id", stopTranscodeHandler(svc))
	authed.GET("/cloud115/media/:id/master.m3u8", cloud115HLSMasterHandler(svc))
	authed.HEAD("/cloud115/media/:id/master.m3u8", cloud115HLSMasterHandler(svc))
	authed.GET("/cloud115/hls/:session/:key", cloud115HLSSessionHandler(svc))
	authed.HEAD("/cloud115/hls/:session/:key", cloud115HLSSessionHandler(svc))

	authed.GET("/img", imageProxyHandler(svc))
}

func registerAuthedCollectionRoutes(authed *gin.RouterGroup, svc *service.Container) {
	authed.GET("/history", recentHistoryHandler(svc))
	authed.POST("/history", recordProgressHandler(svc))

	authed.GET("/favourites", listFavouritesHandler(svc))
	authed.POST("/favourites/:id", toggleFavouriteHandler(svc))

	authed.GET("/storage", storageBreakdownHandler(svc))

	authed.GET("/playlists", listPlaylistsHandler(svc))
	authed.POST("/playlists", createPlaylistHandler(svc))
	authed.GET("/playlists/:id", getPlaylistHandler(svc))
	authed.PUT("/playlists/:id", renamePlaylistHandler(svc))
	authed.POST("/playlists/:id/items", addPlaylistItemHandler(svc))
	authed.DELETE("/playlists/:id/items/:media_id", removePlaylistItemHandler(svc))
	authed.DELETE("/playlists/:id", deletePlaylistHandler(svc))
}
