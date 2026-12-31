package service

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Ferrymania/nook/internal/model"
	"github.com/Ferrymania/nook/internal/repository"
)

type mediaListCacheValue struct {
	Items []model.Media `json:"items"`
	Total int64         `json:"total"`
}

func (s *MediaService) mediaListCacheKey(libraryID string, libraryIDs []string, page, pageSize int, filter repository.MediaQueryFilter) string {
	allowed := append([]string(nil), filter.AllowedLibraryIDs...)
	libs := append([]string(nil), libraryIDs...)
	sort.Strings(allowed)
	sort.Strings(libs)
	sum := sha1.Sum([]byte(strings.Join([]string{
		libraryID,
		strings.Join(libs, ","),
		fmt.Sprintf("%d:%d", page, pageSize),
		strings.Join(allowed, ","),
		filter.SeriesID,
		filterFingerprint(filter),
	}, "|")))
	return s.cache.mediaKeyPrefix(mediaLibraryPrefix, libraryID) + "list:" + hex.EncodeToString(sum[:])
}

// filterFingerprint 把影响结果的筛选维度序列化成稳定字符串。
//
// 缓存键必须覆盖所有会改变结果的过滤条件：漏一个就会出现「先打开未筛选列表，
// 再筛选时命中旧缓存」这类脏读（返回不带筛选的数据）。新增过滤字段时只改这里。
func filterFingerprint(filter repository.MediaQueryFilter) string {
	genres := append([]string(nil), filter.Genres...)
	sort.Strings(genres)
	return strings.Join([]string{
		fmt.Sprintf("content-rating=%d:%t", filter.MaxContentRatingLevel, filter.HideUnrated),
		"genres=" + strings.Join(genres, ","),
		fmt.Sprintf("year=%d-%d", filter.YearMin, filter.YearMax),
		fmt.Sprintf("rating=%.2f", filter.RatingMin),
		fmt.Sprintf("unwatched=%t:%s", filter.UnwatchedOnly, filter.UnwatchedUserID),
	}, "&")
}

func (s *MediaService) libraryPreviewCacheKey(libraries []model.Library, cardLimit int, filter repository.MediaQueryFilter, includeCounts bool) string {
	libIDs := make([]string, len(libraries))
	for i, lib := range libraries {
		libIDs[i] = lib.ID
	}
	sort.Strings(libIDs)
	var libraryID string
	if len(libIDs) == 1 {
		libraryID = libIDs[0]
	}
	allowed := append([]string(nil), filter.AllowedLibraryIDs...)
	sort.Strings(allowed)
	sum := sha1.Sum([]byte(strings.Join([]string{
		"preview:recent-added:v2:canonical-series",
		strings.Join(libIDs, ","),
		fmt.Sprintf("%d:%t", cardLimit, includeCounts),
		strings.Join(allowed, ","),
		filter.SeriesID,
		filterFingerprint(filter),
	}, "|")))
	return s.cache.mediaKeyPrefix(mediaLibraryPrefix, libraryID) + "preview:" + hex.EncodeToString(sum[:])
}

func (s *MediaService) seriesCardsCacheKey(libraryID string, visibility MediaVisibility) string {
	allowed := append([]string(nil), visibility.AllowedLibraryIDs...)
	sort.Strings(allowed)
	sum := sha1.Sum([]byte(strings.Join([]string{
		libraryID,
		strings.Join(allowed, ","),
		fmt.Sprintf("%d:%t", visibility.MaxContentRatingLevel, visibility.HideUnrated),
	}, "|")))
	return s.cache.mediaKeyPrefix(mediaLibraryPrefix, libraryID) + "series-cards:" + hex.EncodeToString(sum[:])
}

func libraryCountSuffix(filter repository.MediaQueryFilter) string {
	allowed := append([]string(nil), filter.AllowedLibraryIDs...)
	sort.Strings(allowed)
	return "count:" + hashObjectCacheKey([]string{strings.Join(allowed, ","), filter.SeriesID, filterFingerprint(filter)})
}

func (s *MediaService) mediaCacheTTLSeconds() int {
	if s == nil || s.cfg == nil || s.cfg.Cache.MediaTTLSeconds < 1 {
		return 90
	}
	return s.cfg.Cache.MediaTTLSeconds
}

// mediaObjectTTL 对象缓存与字节缓存共用时长和失效范围。
func (s *MediaService) mediaObjectTTL() time.Duration {
	return time.Duration(s.mediaCacheTTLSeconds()) * time.Second
}

// derivedReadCacheTTL 给首页预览、剧集分组、库计数这类派生读缓存一个更长的
// 下限。扫描、刮削和删改会主动刷新受影响的库。
func (s *MediaService) derivedReadCacheTTL() time.Duration {
	ttl := s.mediaObjectTTL()
	const floor = 10 * time.Minute
	if ttl < floor {
		return floor
	}
	return ttl
}

func hashObjectCacheKey(parts []string) string {
	sum := sha1.Sum([]byte(strings.Join(parts, "|")))
	return hex.EncodeToString(sum[:])
}

// groupedItemsCacheKey caches the fully grouped version list. Version grouping
// requires scanning every row in the library, so recomputing it for each page
// request makes pagination O(pages × library size) instead of O(library size).
// Only the grouped result is cached; caching the ungrouped rows as well would
// duplicate large libraries in the process memory for no additional hit path.
func (s *MediaService) groupedItemsCacheKey(libraryID string, libraryIDs []string, filter repository.MediaQueryFilter) string {
	libs := append([]string(nil), libraryIDs...)
	sort.Strings(libs)
	allowed := append([]string(nil), filter.AllowedLibraryIDs...)
	sort.Strings(allowed)
	return s.cache.mediaKeyPrefix(mediaLibraryPrefix, libraryID) + "grouped-items:" + hashObjectCacheKey([]string{
		libraryID,
		strings.Join(libs, ","),
		strings.Join(allowed, ","),
		filter.SeriesID,
		filterFingerprint(filter),
	})
}

// libraryRowsCacheKey 整库可见行 + 预计算剧集索引的对象缓存（剧集卡片/剧集
// 列表共用一次 SQL 加载与一次 key 解析）。
func (s *MediaService) libraryRowsCacheKey(libraryID string, visibility MediaVisibility) string {
	allowed := append([]string(nil), visibility.AllowedLibraryIDs...)
	sort.Strings(allowed)
	return s.cache.mediaKeyPrefix(mediaLibraryPrefix, libraryID) + "library-rows:" + hashObjectCacheKey([]string{
		fmt.Sprintf("%d:%t", visibility.MaxContentRatingLevel, visibility.HideUnrated),
		libraryID,
		strings.Join(allowed, ","),
	})
}

// libraryCardsObjectKey 系列卡片结果的对象缓存（与 seriesCardsCacheKey 同维度，
// 换独立前缀避免与字节缓存 key 冲突）。
func (s *MediaService) libraryCardsObjectKey(libraryID string, visibility MediaVisibility) string {
	return s.seriesCardsCacheKey(libraryID, visibility) + ":obj"
}

// A media write affects its own library and cross-library queries. Library
// creation, removal and path changes can affect display mapping in every library.
const (
	mediaLibraryPrefix = "media:library:"
	mediaGlobalPrefix  = "media:global:"
	mediaDisplayPrefix = "media:obj:library-metadata:"
	embyLibraryPrefix  = "media:emby:library:"
	embyGlobalPrefix   = "media:emby:global:"
)

// Keep the generation in the key used by both singleflight and the cache.
// A read started before a write can finish, but cannot repopulate the new key.
// Only writes register library IDs, so arbitrary request IDs cannot grow the map.
func (c *RuntimeCacheService) mediaKeyPrefix(prefix, libraryID string) string {
	if libraryID == "" {
		if prefix == embyLibraryPrefix {
			prefix = embyGlobalPrefix
		} else {
			prefix = mediaGlobalPrefix
		}
		return prefix + strconv.FormatUint(c.prefixGeneration(prefix), 10) + ":"
	}
	id := hex.EncodeToString([]byte(libraryID))
	namespace := prefix + id + ":"
	var generation uint64
	if c != nil {
		c.mu.RLock()
		generation = max(c.generations[prefix], c.libraryGenerations[id])
		c.mu.RUnlock()
	}
	return namespace + strconv.FormatUint(generation, 10) + ":"
}

func (c *RuntimeCacheService) invalidateLibraryMedia(libraryIDs ...string) {
	if c == nil {
		return
	}
	all := len(libraryIDs) == 0
	changed := make(map[string]bool, len(libraryIDs))
	for _, id := range libraryIDs {
		if id == "" {
			all = true
			break
		}
		changed[hex.EncodeToString([]byte(id))] = true
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if all {
		clear(c.libraryGenerations)
	} else {
		for id := range changed {
			c.libraryGenerations[id] = c.nextSeqLocked()
		}
	}
	c.deleteMatchingLocked(func(key string) bool {
		if strings.HasPrefix(key, "stats:") {
			return true
		}
		if !strings.HasPrefix(key, "media:") {
			return false
		}
		if all {
			return true
		}
		for _, prefix := range []string{mediaLibraryPrefix, embyLibraryPrefix} {
			if rest, ok := strings.CutPrefix(key, prefix); ok {
				id, _, _ := strings.Cut(rest, ":")
				return changed[id]
			}
		}
		// Any unscoped query (e.g. recommendations or totals) can depend on
		// the changed library. The display map depends only on library settings.
		return !strings.HasPrefix(key, mediaDisplayPrefix)
	})
}

func (s *MediaService) invalidateMediaCache(ctx context.Context) {
	if s != nil {
		s.cache.invalidateLibraryMedia()
	}
}
