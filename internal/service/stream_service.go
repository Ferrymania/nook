package service

import (
	"context"
	"errors"
	"net/http"

	"go.uber.org/zap"

	"github.com/Ferrymania/nook/internal/config"
	"github.com/Ferrymania/nook/internal/model"
	"github.com/Ferrymania/nook/internal/repository"
)

const (
	STRMEnabledSettingKey                  = "strm.enabled"
	CloudPlaybackModeSettingKey            = "cloud.playback_mode"
	CloudPlaybackSTRMEnabledSettingKey     = "cloud.playback_strm_enabled"
	CloudPlaybackRedirectEnabledSettingKey = "cloud.playback_redirect_proxy_enabled"

	CloudPlaybackModeSTRM          = "strm"
	CloudPlaybackModeRedirectProxy = "redirect_proxy"
)

type CloudPlaybackOptions struct {
	STRMEnabled          bool
	RedirectProxyEnabled bool
	PreferredMode        string
}

// StreamService serves media files with proper Range support so browsers can
// seek into the stream.
type StreamService struct {
	cfg        *config.Config
	log        *zap.Logger
	repo       *repository.Container
	transcoder *TranscoderService
	mediaProbe *MediaProbeService
	sessions   *SessionTrackerService
	strm       *StrmService
	// strmResolve 把 strm 目标解析成最终直链。注入后 /Videos/{id}/stream 能直接
	// 302 到 CDN 地址，省掉 /api/strm/play 那一跳；未注入时保持原有的两跳行为，
	// 因此测试与精简部署不受影响。
	strmResolve func(ctx context.Context, raw, userAgent string) (*StrmPlayResult, error)
	strmProxy   func(context.Context, http.ResponseWriter, *http.Request, *model.Media) error
}

// NewStreamService is the constructor.
func NewStreamService(cfg *config.Config, log *zap.Logger, repo *repository.Container, transcoder *TranscoderService) *StreamService {
	return &StreamService{
		cfg:        cfg,
		log:        log,
		repo:       repo,
		transcoder: transcoder,
	}
}

// SetStrmPlayTargetResolver 注入 strm 播放目标解析器（通常为
// StrmService.ResolvePlayTargetWithUA）。注入后播放链路会在服务端完成换链并直接
// 302 到最终直链，避免客户端在高延迟线路上多跟随一次 302。
func (s *StreamService) SetStrmPlayTargetResolver(resolve func(ctx context.Context, raw, userAgent string) (*StrmPlayResult, error)) *StreamService {
	if s != nil {
		s.strmResolve = resolve
	}
	return s
}

func (s *StreamService) SetMediaProbe(probe *MediaProbeService) {
	if s != nil {
		s.mediaProbe = probe
	}
}

// SetStrmMediaProxy shares the STRM relay with the web and Emby stream routes.
func (s *StreamService) SetStrmMediaProxy(proxy func(context.Context, http.ResponseWriter, *http.Request, *model.Media) error) *StreamService {
	if s != nil {
		s.strmProxy = proxy
	}
	return s
}

// ErrMediaNotFound is returned when the media row or its file is missing.
var ErrMediaNotFound = errors.New("media not found")

// ErrCloudPlaybackUnavailable 表示媒体行存在但属于云盘媒体、且当前无法
// 构造可用的播放重定向（通常是 STRMURL 缺失，需要重新扫描媒体库）。
// 调用方应把它与「媒体不存在」区分开，避免把配置类故障当成 404 返回给播放器。
var ErrCloudPlaybackUnavailable = errors.New("cloud media playback unavailable: media missing play url; re-scan the library")

var ErrCloudPlaybackDisabled = errors.New("cloud media playback disabled by admin settings")

// directPlayOnly reports whether the admin enabled「客户端直连解码」mode,
// in which the host never transcodes (HLS is refused) and all playback is
// handled by the client (direct play / 302 redirect).
func (s *StreamService) directPlayOnly(ctx context.Context) bool {
	if s.repo == nil || s.repo.Setting == nil {
		return false
	}
	v, err := s.repo.Setting.Get(ctx, PlaybackDirectOnlySettingKey)
	if err != nil {
		return false
	}
	return parseBoolSetting(v, false)
}

// Probe re-runs ffprobe against an existing media row and refreshes the
// extracted metadata. Used by the admin UI's "rescan" button.
func (s *StreamService) Probe(ctx context.Context, mediaID string, probe *FFprobeService) error {
	m, err := s.repo.Media.FindByID(ctx, mediaID)
	if err != nil || m == nil {
		return ErrMediaNotFound
	}
	prober := s.mediaProbe
	if prober == nil {
		prober = NewMediaProbeService(s.log, s.repo, probe).SetPlayTargetResolver(s.strmResolve)
	}
	return prober.Probe(ctx, m)
}
