package service

import (
	"context"
	"strings"

	"github.com/Ferrymania/nook/internal/config"
	"github.com/Ferrymania/nook/internal/repository"
)

// PublicServerURL 优先使用 STRM 播放地址，未设置时回退到部署配置。
func PublicServerURL(ctx context.Context, repo *repository.Container, cfg *config.Config) string {
	if repo != nil && repo.Setting != nil {
		if value, err := repo.Setting.Get(ctx, StrmSettingBaseURL); err == nil && strings.TrimSpace(value) != "" {
			return strings.TrimRight(strings.TrimSpace(value), "/")
		}
	}
	if cfg != nil {
		return strings.TrimRight(strings.TrimSpace(cfg.App.ServerURL), "/")
	}
	return ""
}
