package service

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"

	"testing"
	"time"

	"github.com/Ferrymania/nook/internal/model"
	"github.com/Ferrymania/nook/internal/service/cloud"
)

func TestProxyDirectFollowsRedirectAndCancelsUpstream(t *testing.T) {
	t.Parallel()
	started, stopped := make(chan struct{}), make(chan struct{})
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, "/video", http.StatusFound)
			return
		}
		close(started)
		<-r.Context().Done()
		close(stopped)
	}))
	defer upstream.Close()
	svc := &StrmService{streamHTTP: upstream.Client()}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- svc.ProxyDirect(ctx, httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/video", nil), &cloud.DirectLink{URL: upstream.URL + "/redirect"})
	}()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("upstream did not start")
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancel error = %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("proxy ignored cancellation")
	}
	select {
	case <-stopped:
	case <-time.After(3 * time.Second):
		t.Fatal("upstream request was not canceled")
	}
}

type uaBoundProxyProvider struct {
	cloud.Provider
	url string
}

func (p uaBoundProxyProvider) ResolveWithUA(_ context.Context, ref, ua string) (*cloud.DirectLink, error) {
	if ref != "pickcode" || ua != "BoundPlayer/1" {
		return nil, errors.New("wrong player UA used to resolve the video")
	}
	return &cloud.DirectLink{URL: p.url, Headers: map[string]string{"User-Agent": ua}}, nil
}

func TestProxyMediaDirectResolvesWithPlayerUA(t *testing.T) {
	t.Parallel()
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.UserAgent() != "BoundPlayer/1" {
			t.Errorf("CDN UA=%q", r.UserAgent())
		}
		_, _ = w.Write([]byte("original"))
	}))
	defer upstream.Close()
	svc := testStrmService(t)
	account := &model.StrmAccount{Base: model.Base{ID: "ua-account"}, Name: "115", Provider: model.StrmProvider115, Enabled: true}
	if err := svc.repo.StrmAccount.Create(t.Context(), account); err != nil {
		t.Fatal(err)
	}
	svc.provider115Cache[account.ID] = uaBoundProxyProvider{url: upstream.URL}
	media := &model.Media{STRMURL: "/api/strm/play/cloud115/video.mkv?acct=ua-account&pickcode=pickcode"}
	req := httptest.NewRequest(http.MethodGet, "/api/stream/id", nil)
	req.Header.Set("User-Agent", "BoundPlayer/1")
	rec := httptest.NewRecorder()
	if err := svc.ProxyMediaDirect(t.Context(), rec, req, media); err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusOK || rec.Body.String() != "original" || rec.Header().Get("Location") != "" {
		t.Fatalf("proxy response=%d %v %s", rec.Code, rec.Header(), rec.Body.String())
	}
}
