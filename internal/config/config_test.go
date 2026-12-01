package config

import (
	"os"
	"path/filepath"
	"testing"
)

// TestLoadDefaults asserts that a Load on a clean working directory yields
// usable, normalized defaults.
func TestLoadDefaults(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("NOOK_TRANSCODER_ENABLED", "")

	wd, _ := os.Getwd()
	defer func() { _ = os.Chdir(wd) }()
	if err := os.Chdir(dir); err != nil {
		t.Fatalf("chdir: %v", err)
	}

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error: %v", err)
	}
	if cfg.App.Port != 18080 {
		t.Fatalf("expected default port 18080, got %d", cfg.App.Port)
	}
	if cfg.App.MaxCPUThreads != 2 {
		t.Fatalf("expected default MaxCPUThreads 2, got %d", cfg.App.MaxCPUThreads)
	}
	if cfg.AllowsTranscoding() || cfg.Transcoder.EnabledExplicit {
		t.Fatal("a clean install should default to direct play only")
	}
	if cfg.Database.Type != "postgres" {
		t.Fatalf("expected default database type postgres, got %q", cfg.Database.Type)
	}
	if cfg.Logging.Level != "warn" || !cfg.Logging.EnableRotation || cfg.Logging.MaxSizeMB != 20 {
		t.Fatalf("expected warn rotating logs by default, got level=%q rotation=%v max=%d", cfg.Logging.Level, cfg.Logging.EnableRotation, cfg.Logging.MaxSizeMB)
	}
	if cfg.Database.MaxOpenConns != defaultDatabaseMaxOpenConns {
		t.Fatalf("expected default MaxOpenConns %d, got %d", defaultDatabaseMaxOpenConns, cfg.Database.MaxOpenConns)
	}
	if cfg.Cache.MediaTTLSeconds != 90 {
		t.Fatalf("expected default media cache ttl 90, got %d", cfg.Cache.MediaTTLSeconds)
	}
	if cfg.Cache.MemoryMaxSizeMB != DefaultCacheMemoryMaxSizeMB {
		t.Fatalf("expected default runtime cache memory limit %d, got %d", DefaultCacheMemoryMaxSizeMB, cfg.Cache.MemoryMaxSizeMB)
	}
	if cfg.Database.MaxIdleConns != defaultDatabaseMaxIdleConns {
		t.Fatalf("expected default MaxIdleConns %d, got %d", defaultDatabaseMaxIdleConns, cfg.Database.MaxIdleConns)
	}
	if cfg.Secrets.JWTSecret == "" {
		t.Fatalf("expected auto-generated JWT secret")
	}
	// Re-loading must reuse the persisted secret on disk.
	cfg2, err := Load()
	if err != nil {
		t.Fatalf("second Load() error: %v", err)
	}
	if cfg.Secrets.JWTSecret != cfg2.Secrets.JWTSecret {
		t.Fatalf("expected JWT secret to persist across Load() calls")
	}
	if _, err := os.Stat(filepath.Join(cfg.App.DataDir, ".jwt_secret")); err != nil {
		t.Fatalf("expected jwt secret file: %v", err)
	}
}

// TestEnvOverride checks that NOOK_* env vars override the defaults.
func TestEnvOverride(t *testing.T) {
	dir := t.TempDir()
	wd, _ := os.Getwd()
	defer func() { _ = os.Chdir(wd) }()
	if err := os.Chdir(dir); err != nil {
		t.Fatalf("chdir: %v", err)
	}

	t.Setenv("NOOK_APP_PORT", "9090")
	t.Setenv("NOOK_DATABASE_TYPE", "postgres")
	t.Setenv("NOOK_DATABASE_DSN", "postgres://nook:secret@postgres:5432/nook?sslmode=disable")
	t.Setenv("NOOK_CACHE_MEDIA_TTL_SECONDS", "30")
	t.Setenv("NOOK_CACHE_MEMORY_MAX_SIZE_MB", "48")
	t.Setenv("NOOK_TRANSCODER_ENABLED", "true")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error: %v", err)
	}
	if cfg.App.Port != 9090 {
		t.Fatalf("expected port 9090 from env, got %d", cfg.App.Port)
	}
	if cfg.Database.Type != "postgres" || cfg.Database.DSN == "" {
		t.Fatalf("expected postgres database config from env, got type=%q dsn=%q", cfg.Database.Type, cfg.Database.DSN)
	}
	if cfg.Cache.MediaTTLSeconds != 30 || cfg.Cache.MemoryMaxSizeMB != 48 {
		t.Fatalf("expected memory cache config from env, got ttl=%d memory=%d", cfg.Cache.MediaTTLSeconds, cfg.Cache.MemoryMaxSizeMB)
	}
	if !cfg.AllowsTranscoding() || !cfg.Transcoder.EnabledExplicit {
		t.Fatal("NOOK_TRANSCODER_ENABLED=true should enable transcoding")
	}
}

func TestLoadAllowsExplicitSingleConnectionDatabaseConfig(t *testing.T) {
	dir := t.TempDir()
	wd, _ := os.Getwd()
	defer func() { _ = os.Chdir(wd) }()
	if err := os.Chdir(dir); err != nil {
		t.Fatalf("chdir: %v", err)
	}
	if err := os.WriteFile("config.yaml", []byte("database:\n  max_open_conns: 1\n  max_idle_conns: 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error: %v", err)
	}
	if cfg.Database.MaxOpenConns != 1 {
		t.Fatalf("expected explicit MaxOpenConns=1 to be preserved, got %d", cfg.Database.MaxOpenConns)
	}
	if cfg.Database.MaxIdleConns != 1 {
		t.Fatalf("expected explicit MaxIdleConns=1 to be preserved, got %d", cfg.Database.MaxIdleConns)
	}
}
