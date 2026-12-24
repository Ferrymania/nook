package service

import (
	"context"
	"slices"
	"sync"

	"github.com/Ferrymania/nook/internal/config"
	"github.com/Ferrymania/nook/internal/repository"
)

const (
	PlaybackDirectOnlySettingKey  = "playback.direct_only"
	PlaybackProxyRemoteSettingKey = "playback.proxy_remote"
)

var playbackModeKeys = []string{
	PlaybackDirectOnlySettingKey, "transcode.enabled", PlaybackProxyRemoteSettingKey,
	CloudPlaybackModeSettingKey, STRMEnabledSettingKey,
	CloudPlaybackSTRMEnabledSettingKey, CloudPlaybackRedirectEnabledSettingKey,
}

func IsPlaybackModeSetting(key string) bool {
	return key == "transcoder.enabled" || slices.Contains(playbackModeKeys, key)
}

// PlaybackPolicy separates the server's permission to transcode from how it
// delivers original remote bytes. Proxying never implies transcoding.
type PlaybackPolicy struct {
	DirectOnly  bool
	ProxyRemote bool
	Cloud       CloudPlaybackOptions
}

type playbackPolicyKey struct{}
type playbackPolicyCache struct {
	once   sync.Once
	policy PlaybackPolicy
}

// WithPlaybackPolicyCache shares one lazy read across items, versions and
// stream handlers. A new request always observes newly saved settings.
func WithPlaybackPolicyCache(ctx context.Context) context.Context {
	if ctx.Value(playbackPolicyKey{}) != nil {
		return ctx
	}
	return context.WithValue(ctx, playbackPolicyKey{}, &playbackPolicyCache{})
}

func PlaybackPolicyFor(ctx context.Context, cfg *config.Config, repo *repository.Container) PlaybackPolicy {
	if cache, ok := ctx.Value(playbackPolicyKey{}).(*playbackPolicyCache); ok {
		cache.once.Do(func() { cache.policy = loadPlaybackPolicy(ctx, cfg, repo) })
		return cache.policy
	}
	return loadPlaybackPolicy(ctx, cfg, repo)
}

// TranscoderEnabled reads the live engine switch under the same lock used
// when saving settings. The engine still checks it before starting a job.
func TranscoderEnabled(cfg *config.Config) bool {
	config.RuntimeMu.RLock()
	defer config.RuntimeMu.RUnlock()
	return cfg != nil && cfg.Transcoder.Enabled
}

func loadPlaybackPolicy(ctx context.Context, cfg *config.Config, repo *repository.Container) PlaybackPolicy {
	var values map[string]string
	if repo != nil && repo.Setting != nil {
		// Missing settings and read failures retain the deployment defaults.
		values, _ = repo.Setting.GetMany(ctx, playbackModeKeys...)
	}
	engineEnabled := cfg == nil || TranscoderEnabled(cfg)
	directOnly := parseBoolSetting(values[PlaybackDirectOnlySettingKey], false)
	transcodeEnabled := parseBoolSetting(values["transcode.enabled"], true)
	return PlaybackPolicy{
		DirectOnly:  directOnly || !transcodeEnabled || !engineEnabled,
		ProxyRemote: parseBoolSetting(values[PlaybackProxyRemoteSettingKey], false),
		Cloud:       cloudPlaybackOptions(values),
	}
}
