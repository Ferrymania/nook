package service

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

var ErrPathOutOfBounds = errors.New("path is outside the allowed roots")

// CreateOutputFolder creates one folder in an existing configured storage directory.
func (s *StrmService) CreateOutputFolder(ctx context.Context, parent, name string) (string, error) {
	parent = strings.TrimSpace(parent)
	name = strings.TrimSpace(name)
	if !filepath.IsAbs(parent) {
		return "", errors.New("请先进入要新建文件夹的位置")
	}
	if name == "" || name != sanitizeFilename(name) || !filepath.IsLocal(name) || strings.HasPrefix(name, ".") {
		return "", errors.New("请输入有效且可见的文件夹名称")
	}
	parent = filepath.Clean(parent)
	var rootPath, relativeParent string
	for _, allowed := range s.outputFolderRoots(ctx) {
		relative, err := filepath.Rel(allowed, parent)
		if err == nil && filepath.IsLocal(relative) && len(allowed) > len(rootPath) {
			rootPath, relativeParent = allowed, relative
		}
	}
	if rootPath == "" {
		return "", ErrPathOutOfBounds
	}
	root, err := os.OpenRoot(rootPath)
	if err != nil {
		return "", err
	}
	defer root.Close()
	if err := root.Mkdir(filepath.Join(relativeParent, name), 0o755); err != nil {
		return "", err
	}
	return filepath.Join(parent, name), nil
}

func (s *StrmService) outputFolderRoots(ctx context.Context) map[string]string {
	roots := map[string]string{}
	add := func(label, path string) {
		if path == "" {
			return
		}
		abs, err := filepath.Abs(path)
		if err != nil {
			return
		}
		if _, err := os.Stat(abs); err != nil {
			return
		}
		roots[label] = abs
	}
	add("data", s.cfg.App.DataDir)
	add("cache", s.cfg.Cache.CacheDir)
	add("movies", s.cfg.Media.MoviesDir)
	add("tv", s.cfg.Media.TVDir)
	add("anime", s.cfg.Media.AnimeDir)
	add("media", envOrDefault("NOOK_MEDIA_CONTAINER_DIR", "/media"))
	if s.repo == nil || s.repo.Library == nil {
		return roots
	}
	libraries, err := s.repo.Library.List(ctx)
	if err != nil {
		return roots
	}
	for _, library := range libraries {
		if len(library.Roots) == 0 {
			add("library:"+library.Name, resolveMappedDestinationPath(library.Path))
			continue
		}
		for i, root := range library.Roots {
			if !root.Enabled {
				continue
			}
			label := strings.TrimSpace(root.Name)
			if label == "" {
				label = fmt.Sprintf("路径%d", i+1)
			}
			add("library:"+library.Name+":"+label, resolveMappedDestinationPath(root.Path))
		}
	}
	return roots
}
