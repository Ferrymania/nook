package service

import (
	"context"
	"strings"

	"github.com/Ferrymania/nook/internal/config"
	"github.com/Ferrymania/nook/internal/repository"
)

// PublicServerURL returns the operator-configured public Nook base
// URL. It is intentionally read from Setting first so Docker users only need to
// fill one domain in the admin settings page after deployment.
func PublicServerURL(ctx context.Context, repo *repository.Container, cfg *config.Config) string {
	for _, key := range []string{"app.server_url", "server.url", "public.server_url", "strm.base_url"} {
		if repo != nil && repo.Setting != nil {
			if value, err := repo.Setting.Get(ctx, key); err == nil && strings.TrimSpace(value) != "" {
				return strings.TrimRight(strings.TrimSpace(value), "/")
			}
		}
	}
	if cfg != nil && strings.TrimSpace(cfg.App.ServerURL) != "" {
		return strings.TrimRight(strings.TrimSpace(cfg.App.ServerURL), "/")
	}
	return ""
}
