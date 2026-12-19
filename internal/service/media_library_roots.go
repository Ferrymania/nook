package service

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Ferrymania/nook/internal/model"
	"github.com/Ferrymania/nook/internal/repository"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type LibraryRootInput struct {
	ID           string `json:"id,omitempty"`
	Name         string `json:"name,omitempty"`
	Path         string `json:"path"`
	Enabled      *bool  `json:"enabled,omitempty"`
	SortOrder    *int   `json:"sort_order,omitempty"`
	ChangeMode   string `json:"change_mode,omitempty"`
	PreviewToken string `json:"preview_token,omitempty"`
}

// CreateLibrary persists a library after validating that its path exists.
func (s *MediaService) CreateLibrary(ctx context.Context, name, path, kind string) (*model.Library, error) {
	return s.CreateLibraryWithRoots(ctx, name, kind, []LibraryRootInput{{Path: path}})
}

func (s *MediaService) CreateLibraryWithRoots(ctx context.Context, name, kind string, inputs []LibraryRootInput) (*model.Library, error) {
	return s.CreateLibraryWithRootsAndCover(ctx, name, kind, "", inputs)
}

func (s *MediaService) CreateLibraryWithRootsAndCover(ctx context.Context, name, kind, coverURL string, inputs []LibraryRootInput) (*model.Library, error) {
	return s.CreateLibraryWithOptions(ctx, name, kind, coverURL, inputs, LibraryCreateOptions{})
}

var ErrLibraryAlreadyExists = errors.New("同名同类型媒体库已存在，请使用添加目录")

// Settings are persisted with the library and roots, before its initial scan.
type LibraryCreateOptions struct {
	CreateOnly               bool                         `json:"create_only"`
	ScrapeSettings           *model.LibraryScrapeSettings `json:"scrape_settings"`
	AutoProbe                bool                         `json:"auto_probe"`
	PlayedThresholdPct       *int                         `json:"played_threshold_pct"`
	MinResumePct             *int                         `json:"min_resume_pct"`
	MinResumeDurationSeconds *int                         `json:"min_resume_duration_seconds"`
}

func (s *MediaService) CreateLibraryWithOptions(ctx context.Context, name, kind, coverURL string, inputs []LibraryRootInput, options LibraryCreateOptions) (*model.Library, error) {
	playback, err := ResolveLibraryPlaybackSettings(nil, options.PlayedThresholdPct, options.MinResumePct, options.MinResumeDurationSeconds)
	if err != nil {
		return nil, err
	}
	if options.ScrapeSettings != nil {
		if err := validateLibraryScrapeSettings(*options.ScrapeSettings); err != nil {
			return nil, err
		}
	}
	if strings.TrimSpace(name) == "" {
		return nil, errors.New("name required")
	}
	roots, err := normalizeLibraryRootInputs(inputs, true)
	if err != nil {
		return nil, err
	}
	kind = inferLibraryKind(name, roots[0].Path, kind)
	if existing, err := s.findLogicalLibrary(ctx, name, kind); err != nil {
		return nil, err
	} else if existing != nil {
		// Requests with creation settings must never rewrite an existing library.
		if options.CreateOnly || options.ScrapeSettings != nil || options.PlayedThresholdPct != nil || options.MinResumePct != nil || options.MinResumeDurationSeconds != nil {
			return nil, ErrLibraryAlreadyExists
		}
		if strings.TrimSpace(coverURL) != "" {
			if err := s.UpdateLibraryCover(ctx, existing.ID, coverURL); err != nil {
				return nil, err
			}
		}
		lib, err := s.appendLibraryRoots(ctx, existing, roots)
		if err != nil {
			return nil, err
		}
		s.invalidateMediaCache(ctx)
		return lib, nil
	}
	lib := &model.Library{
		Name:                     strings.TrimSpace(name),
		Path:                     roots[0].Path,
		Type:                     kind,
		CoverURL:                 strings.TrimSpace(coverURL),
		Enabled:                  true,
		CarouselEnabled:          true,
		AutoProbe:                options.AutoProbe,
		PlayedThresholdPct:       playback.PlayedThresholdPct,
		MinResumePct:             playback.MinResumePct,
		MinResumeDurationSeconds: playback.MinResumeDurationSeconds,
		ScrapeSettings:           options.ScrapeSettings,
	}
	if err := s.repo.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := repository.New(tx).Library.CreateWithRoots(ctx, lib, roots); err != nil {
			return err
		}
		// GORM substitutes nonzero defaults on Create. Explicit zero disables
		// either resume restriction, so persist those values in the same transaction.
		lib.MinResumePct = playback.MinResumePct
		lib.MinResumeDurationSeconds = playback.MinResumeDurationSeconds
		return tx.Model(lib).Updates(map[string]any{"min_resume_pct": playback.MinResumePct, "min_resume_duration_seconds": playback.MinResumeDurationSeconds}).Error
	}); err != nil {
		return nil, err
	}
	s.invalidateMediaCache(ctx)
	return lib, nil
}

// CreateLibrariesPerSubfolder 为 parent 目录下的每个直接子目录各建一个媒体库，
// 媒体库名取子目录名，路径指向该子目录。kind 为空时按子目录名推断类型。
func (s *MediaService) CreateLibrariesPerSubfolder(ctx context.Context, parent, kind, coverURL string) ([]model.Library, error) {
	return s.CreateLibrariesPerSubfolderWithOptions(ctx, parent, kind, coverURL, LibraryCreateOptions{})
}

func (s *MediaService) CreateLibrariesPerSubfolderWithOptions(ctx context.Context, parent, kind, coverURL string, options LibraryCreateOptions) ([]model.Library, error) {
	parent = strings.TrimSpace(parent)
	if parent == "" {
		return nil, errors.New("parent path required")
	}
	dir, err := resolveAccessibleLibraryPath(parent)
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("read directory failed: %w", err)
	}
	subdirs := make([]string, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		if strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		subdirs = append(subdirs, filepath.Join(dir, entry.Name()))
	}
	if len(subdirs) == 0 {
		return nil, errors.New("no subfolders found")
	}
	created := make([]model.Library, 0, len(subdirs))
	// A conflict or invalid child must not leave a half-created batch behind.
	err = s.repo.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		transactional := NewMediaService(s.cfg, s.log, repository.New(tx))
		for _, subdir := range subdirs {
			name := filepath.Base(subdir)
			lib, err := transactional.CreateLibraryWithOptions(ctx, name, kind, coverURL, []LibraryRootInput{{Path: subdir}}, options)
			if err != nil {
				return fmt.Errorf("create library for %s: %w", subdir, err)
			}
			created = append(created, *lib)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	s.invalidateMediaCache(ctx)
	return created, nil
}

func (s *MediaService) UpdateLibraryCover(ctx context.Context, libraryID, coverURL string) error {
	return s.repo.DB.WithContext(ctx).Model(&model.Library{}).Where("id = ?", libraryID).
		Update("cover_url", strings.TrimSpace(coverURL)).Error
}

// UpdateLibraryFields updates display, automatic probe and playback settings.
func (s *MediaService) UpdateLibraryFields(ctx context.Context, libraryID string, sortOrder *int, carouselEnabled, autoProbe *bool, playedThresholdPct, minResumePct, minResumeDurationSeconds *int) error {
	updates := map[string]any{}
	if playedThresholdPct != nil {
		if err := ValidatePlayedThresholdPct(*playedThresholdPct); err != nil {
			return err
		}
		updates["played_threshold_pct"] = *playedThresholdPct
	}
	if minResumePct != nil {
		updates["min_resume_pct"] = *minResumePct
	}
	if minResumeDurationSeconds != nil {
		updates["min_resume_duration_seconds"] = *minResumeDurationSeconds
	}
	if sortOrder != nil {
		updates["sort_order"] = *sortOrder
	}
	if carouselEnabled != nil {
		updates["carousel_enabled"] = *carouselEnabled
	}
	if autoProbe != nil {
		updates["auto_probe"] = *autoProbe
	}
	if len(updates) == 0 || strings.TrimSpace(libraryID) == "" {
		return nil
	}
	return s.repo.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if playedThresholdPct != nil || minResumePct != nil || minResumeDurationSeconds != nil {
			var lib model.Library
			if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&lib, "id = ?", libraryID).Error; err != nil {
				return err
			}
			if _, err := ResolveLibraryPlaybackSettings(&lib, playedThresholdPct, minResumePct, minResumeDurationSeconds); err != nil {
				return err
			}
		}
		return tx.Model(&model.Library{}).Where("id = ?", libraryID).Updates(updates).Error
	})
}

// ReorderLibraries persists a full media-library ordering.
func (s *MediaService) ReorderLibraries(ctx context.Context, ids []string) error {
	return s.repo.Library.SetSortOrder(ctx, ids)
}

func (s *MediaService) findLogicalLibrary(ctx context.Context, name, kind string) (*model.Library, error) {
	if s == nil || s.repo == nil || s.repo.Library == nil {
		return nil, nil
	}
	libs, err := s.repo.Library.List(ctx)
	if err != nil {
		return nil, err
	}
	nameKey := strings.ToLower(strings.TrimSpace(name))
	typeKey := strings.ToLower(strings.TrimSpace(kind))
	for i := range libs {
		if strings.ToLower(strings.TrimSpace(libs[i].Name)) == nameKey &&
			strings.ToLower(strings.TrimSpace(libs[i].Type)) == typeKey {
			return &libs[i], nil
		}
	}
	return nil, nil
}

func (s *MediaService) appendLibraryRoots(ctx context.Context, lib *model.Library, roots []model.LibraryRoot) (*model.Library, error) {
	if lib == nil {
		return nil, errors.New("library not found")
	}
	if err := s.ensureLibraryRoots(ctx, lib.ID); err != nil {
		return nil, err
	}
	existing, err := s.repo.Library.ListRoots(ctx, lib.ID)
	if err != nil {
		return nil, err
	}
	for i := range roots {
		root := roots[i]
		root.LibraryID = lib.ID
		root.SortOrder = len(existing) + i
		if err := s.ensureLibraryRootPathUnique(ctx, lib.ID, "", root.Path); err != nil {
			return nil, err
		}
		if err := s.repo.Library.CreateRoot(ctx, &root); err != nil {
			return nil, err
		}
	}
	if err := s.syncLibraryPrimaryRoot(ctx, lib.ID); err != nil {
		return nil, err
	}
	return s.repo.Library.FindByID(ctx, lib.ID)
}

func normalizeLibraryRootInputs(inputs []LibraryRootInput, requirePath bool) ([]model.LibraryRoot, error) {
	roots := make([]model.LibraryRoot, 0, len(inputs))
	seen := map[string]struct{}{}
	for i, input := range inputs {
		rawPath := strings.TrimSpace(input.Path)
		if rawPath == "" {
			if requirePath {
				return nil, errors.New("at least one path required")
			}
			continue
		}
		abs, err := normalizeLibraryRootPath(rawPath)
		if err != nil {
			return nil, err
		}
		key := libraryRootPathKey(abs)
		if _, ok := seen[key]; ok {
			return nil, fmt.Errorf("duplicate library path: %s", abs)
		}
		seen[key] = struct{}{}
		enabled := true
		if input.Enabled != nil {
			enabled = *input.Enabled
		}
		roots = append(roots, model.LibraryRoot{
			Name:    strings.TrimSpace(input.Name),
			Path:    abs,
			Enabled: enabled,
		})
		if input.SortOrder != nil {
			roots[len(roots)-1].SortOrder = *input.SortOrder
		} else {
			roots[len(roots)-1].SortOrder = i
		}
	}
	if len(roots) == 0 && requirePath {
		return nil, errors.New("at least one path required")
	}
	return roots, nil
}

func (s *MediaService) ListLibraryRoots(ctx context.Context, libraryID string) ([]model.LibraryRoot, error) {
	if err := s.ensureLibraryRoots(ctx, libraryID); err != nil {
		return nil, err
	}
	return s.repo.Library.ListRoots(ctx, libraryID)
}

func (s *MediaService) AddLibraryRoot(ctx context.Context, libraryID string, input LibraryRootInput) (*model.LibraryRoot, error) {
	lib, err := s.repo.Library.FindByID(ctx, libraryID)
	if err != nil {
		return nil, err
	}
	if lib == nil {
		return nil, errors.New("library not found")
	}
	roots, err := normalizeLibraryRootInputs([]LibraryRootInput{input}, true)
	if err != nil {
		return nil, err
	}
	root := roots[0]
	root.LibraryID = libraryID
	if err := s.ensureLibraryRootPathUnique(ctx, libraryID, "", root.Path); err != nil {
		return nil, err
	}
	if root.SortOrder == 0 {
		existing, _ := s.repo.Library.ListRoots(ctx, libraryID)
		root.SortOrder = len(existing)
	}
	if err := s.repo.Library.CreateRoot(ctx, &root); err != nil {
		return nil, err
	}
	if strings.TrimSpace(lib.Path) == "" {
		_ = s.repo.DB.WithContext(ctx).Model(&model.Library{}).Where("id = ?", libraryID).Update("path", root.Path).Error
	}
	return &root, nil
}

func (s *MediaService) UpdateLibraryRoot(ctx context.Context, libraryID, rootID string, input LibraryRootInput) (*model.LibraryRoot, error) {
	root, err := s.repo.Library.FindRootByID(ctx, libraryID, rootID)
	if err != nil || root == nil {
		return root, err
	}
	if strings.TrimSpace(input.Path) != "" && !sameLibraryPath(input.Path, root.Path) {
		return s.changeLibraryRootPath(ctx, libraryID, rootID, input)
	}
	updates := map[string]any{}
	if input.Name != "" {
		updates["name"] = strings.TrimSpace(input.Name)
	}
	if strings.TrimSpace(input.Path) != "" {
		roots, err := normalizeLibraryRootInputs([]LibraryRootInput{input}, true)
		if err != nil {
			return nil, err
		}
		if err := s.ensureLibraryRootPathUnique(ctx, libraryID, rootID, roots[0].Path); err != nil {
			return nil, err
		}
		updates["path"] = roots[0].Path
		root.Path = roots[0].Path
	}
	if input.Enabled != nil {
		updates["enabled"] = *input.Enabled
		root.Enabled = *input.Enabled
	}
	if input.SortOrder != nil {
		updates["sort_order"] = *input.SortOrder
		root.SortOrder = *input.SortOrder
	}
	if err := s.repo.Library.UpdateRoot(ctx, root, updates); err != nil {
		return nil, err
	}
	if err := s.syncLibraryPrimaryRoot(ctx, libraryID); err != nil {
		return nil, err
	}
	return s.repo.Library.FindRootByID(ctx, libraryID, rootID)
}

func (s *MediaService) DeleteLibraryRoot(ctx context.Context, libraryID, rootID string) error {
	_, err := withMediaPurge(ctx, s.repo, func(p *mediaPurge) error {
		var roots []model.LibraryRoot
		if err := p.tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("library_id = ?", libraryID).Order("sort_order asc, created_at asc").Find(&roots).Error; err != nil {
			return err
		}
		i := slices.IndexFunc(roots, func(r model.LibraryRoot) bool { return r.ID == rootID })
		if i < 0 {
			return errors.New("library root not found")
		}
		if len(roots) <= 1 {
			return errors.New("library must keep at least one path")
		}
		if err := p.remove("library_id = ? AND library_root_id = ?", libraryID, rootID); err != nil {
			return err
		}
		if err := repository.New(p.tx).Library.DeleteRoot(ctx, libraryID, rootID); err != nil {
			return err
		}
		roots = slices.Delete(roots, i, i+1)
		return p.tx.Model(&model.Library{}).Where("id = ?", libraryID).Update("path", roots[0].Path).Error
	})
	if err == nil {
		s.invalidateMediaCache(ctx)
	}
	return err
}

func (s *MediaService) ensureLibraryRoots(ctx context.Context, libraryID string) error {
	lib, err := s.repo.Library.FindByID(ctx, libraryID)
	if err != nil || lib == nil || len(lib.Roots) > 0 || strings.TrimSpace(lib.Path) == "" {
		return err
	}
	root := &model.LibraryRoot{
		LibraryID: libraryID,
		Name:      libraryRootNameForPath(lib.Path),
		Path:      lib.Path,
		Enabled:   lib.Enabled,
		SortOrder: 0,
	}
	return s.repo.Library.CreateRoot(ctx, root)
}

func (s *MediaService) syncLibraryPrimaryRoot(ctx context.Context, libraryID string) error {
	roots, err := s.repo.Library.ListRoots(ctx, libraryID)
	if err != nil || len(roots) == 0 {
		return err
	}
	return s.repo.DB.WithContext(ctx).Model(&model.Library{}).Where("id = ?", libraryID).Update("path", roots[0].Path).Error
}

func (s *MediaService) ensureLibraryRootPathUnique(ctx context.Context, libraryID, exceptRootID, pathValue string) error {
	roots, err := s.repo.Library.ListRoots(ctx, libraryID)
	if err != nil {
		return err
	}
	key := strings.ToLower(filepath.Clean(strings.TrimSpace(pathValue)))
	key = libraryRootPathKey(pathValue)
	for _, existing := range roots {
		if existing.ID == exceptRootID {
			continue
		}
		if libraryRootPathKey(existing.Path) == key {
			return fmt.Errorf("duplicate library path: %s", pathValue)
		}
	}
	return nil
}

func normalizeLibraryRootPath(rawPath string) (string, error) {
	rawPath = strings.TrimSpace(rawPath)
	return resolveAccessibleLibraryPath(rawPath)
}

func libraryRootPathKey(pathValue string) string {
	pathValue = strings.TrimSpace(pathValue)
	return strings.ToLower(filepath.Clean(pathValue))
}

func libraryRootNameForPath(pathValue string) string {
	return filepath.Base(filepath.Clean(pathValue))
}
