package service

import (
	"context"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/Ferrymania/nook/internal/model"
	"github.com/Ferrymania/nook/internal/repository"
)

func (e *EmbyService) applyUserMediaVisibility(ctx context.Context, q *gorm.DB, userID string) *gorm.DB {
	return e.mediaVisibility(ctx, userID).applyToMedia(q)
}

func (visibility MediaVisibility) applyToMedia(q *gorm.DB) *gorm.DB {
	if len(visibility.AllowedLibraryIDs) > 0 {
		q = q.Where("library_id IN ?", visibility.AllowedLibraryIDs)
	}
	return repository.ApplyContentRatingPolicy(q, visibility.ContentRatingPolicy)
}

func (e *EmbyService) filterMediaRowsForUser(ctx context.Context, rows []model.Media, userID string) []model.Media {
	visibility := e.mediaVisibility(ctx, userID)
	if len(visibility.AllowedLibraryIDs) == 0 && !visibility.Restricted() {
		return rows
	}
	out := make([]model.Media, 0, len(rows))
	for i := range rows {
		if visibility.Allows(&rows[i]) {
			out = append(out, rows[i])
		}
	}
	return out
}

func (e *EmbyService) mediaVisibility(ctx context.Context, userID string) MediaVisibility {
	entry, err := e.userVisibility(ctx, userID)
	if err != nil {
		// An empty library allow-list would grant access to every library.
		return MediaVisibility{AllowedLibraryIDs: []string{"__no_access__"}}
	}
	return entry.visibility
}

// Coalesce the account lookup, then apply any request-specific rating override
// separately. Only the account defaults belong in the shared cache.
func (e *EmbyService) userVisibility(ctx context.Context, userID string) (embyVisibilityCacheEntry, error) {
	if e == nil {
		return embyVisibilityCacheEntry{}, nil
	}
	key := strings.TrimSpace(userID)
	e.visibilityMu.RLock()
	entry := e.visibilityCache[key]
	revision := e.visibilityRevision
	e.visibilityMu.RUnlock()
	if !time.Now().Before(entry.expiresAt) {
		result, err, _ := e.visibilityFlight.Do(strconv.FormatUint(revision, 10)+":"+key, func() (any, error) {
			return e.loadUserVisibility(ctx, key, revision)
		})
		if err != nil {
			return embyVisibilityCacheEntry{}, err
		}
		entry = result.(embyVisibilityCacheEntry)
	}
	entry.visibility = requestContentRatingVisibility(ctx, cloneMediaVisibility(entry.visibility))
	return entry, nil
}

func (e *EmbyService) loadUserVisibility(ctx context.Context, key string, revision uint64) (embyVisibilityCacheEntry, error) {
	e.visibilityMu.RLock()
	cached := e.visibilityCache[key]
	e.visibilityMu.RUnlock()
	if time.Now().Before(cached.expiresAt) {
		return cached, nil
	}
	loadCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	var user *model.User
	if key != "" && e.repo != nil && e.repo.User != nil {
		var err error
		user, err = e.repo.User.FindByID(loadCtx, key)
		if err != nil {
			return embyVisibilityCacheEntry{}, err
		}
	}
	cached = embyVisibilityCacheEntry{
		visibility: ExpandMediaVisibilityForMergedCloudLibraries(loadCtx, e.repo, defaultMediaVisibility(user)),
		admin:      user != nil && user.Role == "admin",
		expiresAt:  time.Now().Add(embyVisibilityCacheTTL),
	}
	e.visibilityMu.Lock()
	defer e.visibilityMu.Unlock()
	if revision == e.visibilityRevision {
		if e.visibilityCache == nil || len(e.visibilityCache) > 1000 {
			e.visibilityCache = make(map[string]embyVisibilityCacheEntry)
		}
		e.visibilityCache[key] = cached
	}
	return cached, nil
}

func (e *EmbyService) mergedLibraryIDs(ctx context.Context, libraryID string) []string {
	ids, err := MergedLibraryIDsForLibrary(ctx, e.repo, libraryID)
	if err != nil || len(ids) == 0 {
		return []string{libraryID}
	}
	return ids
}

func cloneMediaVisibility(visibility MediaVisibility) MediaVisibility {
	if visibility.AllowedLibraryIDs != nil {
		visibility.AllowedLibraryIDs = append([]string(nil), visibility.AllowedLibraryIDs...)
	}
	return visibility
}

func (e *EmbyService) libraryVisibleFromCachedVisibility(lib model.Library, visibility MediaVisibility) bool {
	return LibraryIDAllowed(visibility, lib.ID)
}

func requestContentRatingVisibility(ctx context.Context, visibility MediaVisibility) MediaVisibility {
	if p, ok := ctx.Value(contentRatingContextKey{}).(model.ContentRatingPolicy); ok {
		visibility.ContentRatingPolicy = p
	}
	return visibility
}
