package handler

import (
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	"github.com/Ferrymania/nook/internal/config"
	"github.com/Ferrymania/nook/internal/service"
)

func TestEmbyItemImageRouteResolvesTMDbPersonID(t *testing.T) {
	imageData, err := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAusB9Y9Zl9sAAAAASUVORK5CYII=")
	if err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{
		Cache:   config.CacheConfig{CacheDir: t.TempDir()},
		Secrets: config.SecretsConfig{TMDbImageProxy: "https://images.example.test/t/p"},
	}
	tmdb := service.NewTMDbProvider(cfg, zap.NewNop(), nil)
	emby := service.NewEmbyService(cfg, zap.NewNop(), nil).SetTMDbProvider(tmdb)
	proxy := service.NewImageProxy(cfg, zap.NewNop())
	svc := &service.Container{Emby: emby, ImageProxy: proxy}

	raw, err := emby.PersonImageURL(t.Context(), "person~tmdb~101", "Primary", "tmdb:/actor.jpg?p2")
	if err != nil || raw != "https://images.example.test/t/p/w300/actor.jpg" {
		t.Fatalf("resolved raw=%q err=%v", raw, err)
	}

	cacheDir := filepath.Join(cfg.Cache.CacheDir, "images", "originals")
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(cacheDir, fmt.Sprintf("%x", sha256.Sum256([]byte(raw))))
	if err := os.WriteFile(path, imageData, 0o644); err != nil {
		t.Fatal(err)
	}

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Params = gin.Params{
		{Key: "id", Value: "person~tmdb~101"},
		{Key: "type", Value: "Primary"},
	}
	c.Request = httptest.NewRequest(http.MethodGet, "/emby/Items/person~tmdb~101/Images/Primary?tag=tmdb%3A%2Factor.jpg%3Fp2", nil)
	embyItemImageHandler(svc)(c)

	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	if got := len(w.Body.Bytes()); got != len(imageData) {
		t.Fatalf("image bytes=%d want %d", got, len(imageData))
	}
}
