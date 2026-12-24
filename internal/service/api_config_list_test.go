package service

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"go.uber.org/zap"

	"github.com/Ferrymania/nook/internal/helper"
	"github.com/Ferrymania/nook/internal/model"
	"github.com/Ferrymania/nook/internal/repository"
)

func TestAPIConfigRejectsPlaintextStoredKey(t *testing.T) {
	t.Parallel()
	repos := repository.New(newServiceTestDB(t))
	cipher := NewCryptoService("test-secret", zap.NewNop())
	svc := NewAPIConfigService(zap.NewNop(), repos, cipher)
	const plaintext = "plaintext-api-key-fixture"
	if err := repos.DB.Create(&model.APIConfig{Provider: "tmdb", APIKey: plaintext}).Error; err != nil {
		t.Fatal(err)
	}
	for name, read := range map[string]func() error{
		"resolve":    func() error { _, err := svc.Resolve(t.Context(), "tmdb"); return err },
		"get":        func() error { _, err := svc.Get(t.Context(), "tmdb"); return err },
		"list":       func() error { _, err := svc.List(t.Context()); return err },
		"connection": func() error { _, err := svc.TestConnection(t.Context(), "tmdb"); return err },
	} {
		t.Run(name, func(t *testing.T) {
			err := read()
			if !errors.Is(err, helper.ErrSecretNotEncrypted) {
				t.Fatalf("read error = %v, want unencrypted credential error", err)
			}
			if strings.Contains(err.Error(), plaintext) {
				t.Fatal("credential leaked in error")
			}
		})
	}
	replacement := "replacement-key"
	if _, err := svc.Update(t.Context(), "tmdb", APIConfigPatch{APIKey: &replacement}); err != nil {
		t.Fatal(err)
	}
	resolved, err := svc.Resolve(t.Context(), "tmdb")
	if err != nil || resolved.APIKey != replacement {
		t.Fatalf("replacement key must be encrypted and readable: %v", err)
	}
}

func TestAPIConfigConnectionUsesSavedCredentials(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	log := zap.NewNop()
	svc := NewAPIConfigService(log, repository.New(newServiceTestDB(t)), NewCryptoService("test-secret", log))
	key := "fixture+key&value"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/proxy/configuration":
			if r.URL.Query().Get("api_key") != key || r.Header.Get("Authorization") != "" {
				t.Error("expected TMDb query authentication")
			}
		case "/v1/models":
			if r.Header.Get("Authorization") != "Bearer "+key || r.URL.RawQuery != "" {
				t.Error("expected bearer authentication")
			}
			w.WriteHeader(http.StatusUnauthorized)
		default:
			t.Errorf("unexpected connection test path %q", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	svc.tmdbProxy = server.URL + "/proxy/"

	if got, err := svc.TestConnection(ctx, "tmdb"); got != "error" || err == nil {
		t.Fatalf("missing configuration = %q, %v", got, err)
	}
	for _, provider := range []string{"tmdb", "openai", "deepseek", "siliconflow", "bangumi"} {
		base, want := server.URL+"/v1", "invalid"
		switch provider {
		case "tmdb":
			base, want = "", "success"
		case "bangumi":
			want = "unknown"
		}
		view, err := svc.Update(ctx, provider, APIConfigPatch{APIKey: &key, BaseURL: &base})
		if err != nil || view.Enabled || !view.HasKey || view.MaskedKey == key {
			t.Fatalf("%s: expected disabled provider with a masked key, err = %v", provider, err)
		}
		got, err := svc.TestConnection(ctx, provider)
		if got != want || (err == nil) != (want == "success") {
			t.Fatalf("%s: got %q, %v, want %q", provider, got, err, want)
		}
	}
	if err := svc.Delete(ctx, "tmdb"); err != nil {
		t.Fatal(err)
	}
	if got, err := svc.TestConnection(ctx, "tmdb"); got != "error" || err == nil || err.Error() != "API key is required" {
		t.Fatalf("cleared key = %q, %v", got, err)
	}
}

func TestAPIConfigListHidesScraperSourcesAndPrioritizesConfigured(t *testing.T) {
	db := newServiceTestDB(t)
	svc := NewAPIConfigService(zap.NewNop(), repository.New(db), NewCryptoService("test-secret", zap.NewNop()))
	ctx := t.Context()
	if err := svc.SeedDefaults(ctx); err != nil {
		t.Fatal(err)
	}
	var scraperDefaults int64
	if err := db.Model(&model.APIConfig{}).Where("provider IN ?", []string{"adult", "douban", "retired_source"}).Count(&scraperDefaults).Error; err != nil {
		t.Fatal(err)
	}
	if scraperDefaults != 0 {
		t.Fatal("scraper providers must not be seeded")
	}
	for _, provider := range []string{"tmdb", "bangumi", "adult", "douban", "retired_source"} {
		key := "configured-" + provider + "-key"
		item, err := svc.Update(ctx, provider, APIConfigPatch{APIKey: &key})
		if err != nil {
			t.Fatal(err)
		}
		if item.Enabled {
			t.Fatalf("saving a key enabled %s without an explicit choice", provider)
		}
	}
	enabled := true
	if _, err := svc.Update(ctx, "bangumi", APIConfigPatch{Enabled: &enabled}); err != nil {
		t.Fatal(err)
	}
	if err := svc.SeedDefaults(ctx); err != nil {
		t.Fatal(err)
	}
	items, err := svc.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	providers := make([]string, 0, len(items))
	for _, item := range items {
		providers = append(providers, item.Provider)
		if item.Enabled != (item.Provider == "bangumi") {
			t.Fatalf("provider %s enabled = %t after reseeding", item.Provider, item.Enabled)
		}
		if item.HasKey && (item.MaskedKey == "" || item.MaskedKey == "configured-"+item.Provider+"-key") {
			t.Fatalf("configured key must remain masked: %s", item.Provider)
		}
	}
	want := []string{"bangumi", "tmdb", "fanart", "openai", "thetvdb"}
	if !reflect.DeepEqual(providers, want) || !items[0].HasKey || !items[1].HasKey {
		t.Fatalf("provider order = %v, want %v with configured keys first", providers, want)
	}
	if err := svc.Delete(ctx, "bangumi"); err != nil {
		t.Fatal(err)
	}
	items, err = svc.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if items[0].Provider != "tmdb" || !items[0].HasKey || items[1].Provider != "bangumi" || items[1].HasKey {
		t.Fatal("clearing a key must return its provider to the unconfigured section")
	}
}

func TestAPIConfigEnablingRequiresCredentials(t *testing.T) {
	t.Parallel()
	db := newServiceTestDB(t)
	log := zap.NewNop()
	svc := NewAPIConfigService(log, repository.New(db), NewCryptoService("test-secret", log))
	svc.deploymentKeys = map[string]bool{"tmdb": true}
	ctx := t.Context()
	enabled, key, clear := true, "test-key", "<clear>"
	for _, provider := range []string{"thetvdb", "fanart", "openai"} {
		if _, err := svc.Update(ctx, provider, APIConfigPatch{Enabled: &enabled}); err == nil {
			t.Fatalf("enabled %s without a key", provider)
		}
	}

	// Simulate a row enabled before the credential requirement was introduced.
	if err := db.Create(&model.APIConfig{Provider: "thetvdb", Enabled: true}).Error; err != nil {
		t.Fatal(err)
	}
	if item, err := svc.Get(ctx, "thetvdb"); err != nil || item.Enabled {
		t.Fatalf("keyless legacy row should appear disabled: %+v, %v", item, err)
	}
	if item, err := svc.Update(ctx, "thetvdb", APIConfigPatch{APIKey: &key}); err != nil || item.Enabled || !item.HasKey {
		t.Fatalf("saving the first key should keep the switch off: %+v, %v", item, err)
	}
	if item, err := svc.Update(ctx, "thetvdb", APIConfigPatch{Enabled: &enabled}); err != nil || !item.Enabled {
		t.Fatalf("saved key should allow enabling: %+v, %v", item, err)
	}
	if _, err := svc.Update(ctx, "thetvdb", APIConfigPatch{Enabled: &enabled, APIKey: &clear}); err == nil {
		t.Fatal("accepted enabling and clearing the key in the same request")
	}
	if err := svc.Delete(ctx, "thetvdb"); err != nil {
		t.Fatal(err)
	}
	if item, err := svc.Get(ctx, "thetvdb"); err != nil || item.Enabled || item.HasKey {
		t.Fatalf("clearing the only key should disable the provider: %+v, %v", item, err)
	}
	for _, provider := range []string{"tmdb", "bangumi"} {
		if item, err := svc.Update(ctx, provider, APIConfigPatch{Enabled: &enabled, APIKey: &key}); err != nil || !item.Enabled {
			t.Fatalf("enabling %s with a key failed: %+v, %v", provider, item, err)
		}
		if err := svc.Delete(ctx, provider); err != nil {
			t.Fatal(err)
		}
		if item, err := svc.Get(ctx, provider); err != nil || !item.Enabled || item.HasKey || item.KeyFromConfig != (provider == "tmdb") {
			t.Fatalf("%s should remain usable after clearing the saved key: %+v, %v", provider, item, err)
		}
	}
}
