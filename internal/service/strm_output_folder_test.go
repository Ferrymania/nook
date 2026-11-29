package service

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"go.uber.org/zap"

	"github.com/Ferrymania/nook/internal/config"
	"github.com/Ferrymania/nook/internal/model"
	"github.com/Ferrymania/nook/internal/repository"
)

func TestStrmOutputFolderIgnoresRetiredDownloadAndOrganizeRoots(t *testing.T) {
	db := newServiceTestDB(t, &model.Library{}, &model.LibraryRoot{}, &model.Media{}, &model.Setting{})
	repos := repository.New(db)
	cfg := &config.Config{}
	cfg.App.DataDir = t.TempDir()
	svc := NewStrmService(cfg, zap.NewNop(), repos, nil)
	legacyPaths := []string{t.TempDir()}
	t.Setenv("NOOK_DOWNLOAD_CONTAINER_DIR", legacyPaths[0])
	for _, key := range []string{"organize.source_dir", "organize.target_dir", "downloader.savepath", "qbittorrent.savepath"} {
		directory := t.TempDir()
		legacyPaths = append(legacyPaths, directory)
		if err := repos.Setting.Set(t.Context(), key, directory); err != nil {
			t.Fatal(err)
		}
	}
	for _, directory := range legacyPaths {
		if _, err := svc.CreateOutputFolder(t.Context(), directory, "child"); !errors.Is(err, ErrPathOutOfBounds) {
			t.Fatalf("CreateOutputFolder(%q) error = %v, want out-of-bounds", directory, err)
		}
	}
	// An explicit library root remains usable, even when its directory is named downloads.
	directory := filepath.Join(t.TempDir(), "downloads")
	if err := os.MkdirAll(directory, 0o755); err != nil {
		t.Fatal(err)
	}
	library := &model.Library{Name: "显式下载目录", Path: directory, Type: "movie", Enabled: true}
	if err := repos.Library.Create(t.Context(), library); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.CreateOutputFolder(t.Context(), directory, "影片"); err != nil {
		t.Fatalf("explicit library root must remain writable: %v", err)
	}
}

func TestStrmOutputFolderIncludesAllEnabledLibraryRoots(t *testing.T) {
	rootA := t.TempDir()
	rootB := t.TempDir()
	rootDisabled := t.TempDir()
	nestedB := filepath.Join(rootB, "second-root")
	if err := os.MkdirAll(nestedB, 0o755); err != nil {
		t.Fatal(err)
	}
	db := newServiceTestDB(t, &model.Library{}, &model.LibraryRoot{}, &model.Media{}, &model.Setting{})
	repos := repository.New(db)
	lib := &model.Library{Name: "电影", Path: rootA, Type: "movie", Enabled: true}
	if err := repos.Library.CreateWithRoots(t.Context(), lib, []model.LibraryRoot{
		{Name: "硬盘1", Path: rootA, Enabled: true},
		{Name: "硬盘2", Path: rootB, Enabled: true, SortOrder: 1},
		{Name: "硬盘3", Path: rootDisabled, Enabled: false, SortOrder: 2},
	}); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{}
	cfg.App.DataDir = t.TempDir()
	cfg.Cache.CacheDir = t.TempDir()
	svc := NewStrmService(cfg, zap.NewNop(), repos, nil)

	for _, parent := range []string{rootA, nestedB} {
		want := filepath.Join(parent, "新目录")
		if created, err := svc.CreateOutputFolder(t.Context(), parent, "新目录"); err != nil || created != want {
			t.Fatalf("CreateOutputFolder(%q) = %q, %v, want %q", parent, created, err, want)
		}
	}
	if _, err := svc.CreateOutputFolder(t.Context(), rootDisabled, "新目录"); !errors.Is(err, ErrPathOutOfBounds) {
		t.Fatalf("disabled library root error = %v, want out-of-bounds", err)
	}
}
