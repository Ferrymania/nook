package service

import (
	"bytes"
	"image"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"go.uber.org/zap"
)

func TestImageProxyRemoteVariantsSurviveOriginalPrune(t *testing.T) {
	t.Parallel()
	raw := testImageOrigin + "/poster.png"
	original := encodeTestPNG(t, 640, 960, 255)
	calls := 0
	proxy := &ImageProxy{cacheDir: t.TempDir(), log: zap.NewNop()}
	proxy.client = &http.Client{Transport: imageTestTransport(func(req *http.Request) (*http.Response, error) {
		calls++
		status := http.StatusOK
		if original == nil {
			status = http.StatusBadGateway
		}
		return &http.Response{
			StatusCode: status, Header: make(http.Header), Request: req,
			Body: io.NopCloser(bytes.NewReader(original)),
		}, nil
	})}
	serve := func(query string, width, height int) []byte {
		t.Helper()
		rec := httptest.NewRecorder()
		if err := proxy.Serve(t.Context(), rec, httptest.NewRequest(http.MethodGet, "/api/img?"+query, nil), raw); err != nil {
			t.Fatal(err)
		}
		cfg, _, err := image.DecodeConfig(bytes.NewReader(rec.Body.Bytes()))
		if err != nil || cfg.Width != width || cfg.Height != height {
			t.Fatalf("%s returned %dx%d, want %dx%d, err=%v", query, cfg.Width, cfg.Height, width, height, err)
		}
		return rec.Body.Bytes()
	}
	card := serve("maxWidth=240", 240, 360)
	_, path, _ := proxy.remoteImageCachePathsForValidated(raw)
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := PruneImageCachePools(ImageCachePools(proxy.cacheDir, 1, 0), 0); err != nil {
		t.Fatal(err)
	}
	mustNotExist(t, path)
	original = nil
	if !bytes.Equal(card, serve("maxWidth=240", 240, 360)) {
		t.Fatal("thumbnail changed after original was pruned")
	}
	serve("maxWidth=80", 80, 120)
	if calls != 1 {
		t.Fatalf("expected cached variants without re-downloading, got %d calls", calls)
	}
	// 即使原图已清除，强制刷新失败也保留旧图；成功时所有档位必须切换。
	serve("maxWidth=240&refresh=1", 240, 360)
	original = encodeTestPNG(t, 640, 320, 255)
	serve("maxWidth=240&refresh=1", 240, 120)
	serve("maxWidth=80", 80, 40)
	if calls != 3 {
		t.Fatalf("expected one fetch per explicit refresh, got %d total calls", calls)
	}
	// 模拟刷新前已经开始的缩放任务迟到，不得覆盖新图。
	variant := proxy.remoteResizeSource(path).variantPath(imageResizeOptions{MaxWidth: 240})
	proxy.writeResizeCache(variant, card, path, before)
	serve("maxWidth=240", 240, 120)
	if err := proxy.RemoveCached(raw); err != nil {
		t.Fatal(err)
	}
	mustNotExist(t, variant)
	original = encodeTestPNG(t, 640, 640, 255)
	serve("maxWidth=80", 80, 80)
	if calls != 4 {
		t.Fatalf("expected a new download after explicit removal, got %d total calls", calls)
	}
}
