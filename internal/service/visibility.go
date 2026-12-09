package service

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/Ferrymania/nook/internal/model"
	"github.com/Ferrymania/nook/internal/repository"
)

// UserAccountMediaVisibility applies administrator-assigned library access.
func UserAccountMediaVisibility(ctx context.Context, repo *repository.Container, userID string) MediaVisibility {
	if repo == nil || repo.User == nil || userID == "" {
		return MediaVisibility{}
	}
	user, _ := repo.User.FindByID(ctx, userID)
	return accountMediaVisibility(user)
}

func accountMediaVisibility(user *model.User) MediaVisibility {
	if user != nil && user.Role != "admin" {
		return MediaVisibility{AllowedLibraryIDs: user.DecodeAllowedLibraryIDs()}
	}
	return MediaVisibility{}
}

// UserDefaultMediaVisibility applies the same account preferences to web and
// Emby-compatible clients. A user's selection can only narrow administrator access.
func UserDefaultMediaVisibility(ctx context.Context, repo *repository.Container, userID string) MediaVisibility {
	if repo == nil || repo.User == nil || userID == "" {
		return MediaVisibility{}
	}
	user, _ := repo.User.FindByID(ctx, userID)
	return defaultMediaVisibility(user)
}

func defaultMediaVisibility(user *model.User) MediaVisibility {
	visibility := accountMediaVisibility(user)
	if user == nil {
		return visibility
	}
	settings := user.DecodePlaybackSettings()
	visibility.ContentRatingPolicy = model.ContentRatingPolicy{MaxContentRatingLevel: model.ContentRatingLevel(settings.ContentRatingLimit, "US"), HideUnrated: settings.HideUnrated}
	visibility.AllowedLibraryIDs = IntersectStrings(visibility.AllowedLibraryIDs, settings.AllowedLibraryIDs)
	return visibility
}

// IntersectStrings 计算两个字符串切片的交集。
func IntersectStrings(a, b []string) []string {
	if len(a) == 0 {
		return b
	}
	if len(b) == 0 {
		return a
	}
	set := make(map[string]struct{}, len(b))
	for _, s := range b {
		set[s] = struct{}{}
	}
	var out []string
	for _, s := range a {
		if _, ok := set[s]; ok {
			out = append(out, s)
		}
	}
	if len(out) == 0 {
		return []string{"__no_access__"}
	}
	return out
}

// DecodeAllowedLibraryIDs normalises an allowed-library JSON string.
func DecodeAllowedLibraryIDs(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var ids []string
	if err := json.Unmarshal([]byte(raw), &ids); err != nil {
		return nil
	}
	out := ids[:0]
	for _, id := range ids {
		if strings.TrimSpace(id) != "" {
			out = append(out, strings.TrimSpace(id))
		}
	}
	return out
}

// LibraryIDAllowed reports whether libraryID is permitted by the allow-list.
// An empty AllowedLibraryIDs means unrestricted access.
func LibraryIDAllowed(visibility MediaVisibility, libraryID string) bool {
	if len(visibility.AllowedLibraryIDs) == 0 {
		return true
	}
	for _, id := range visibility.AllowedLibraryIDs {
		if id == libraryID {
			return true
		}
	}
	return false
}

// LibraryVisibleForUser applies library access permissions to a library card/folder.
func LibraryVisibleForUser(_ context.Context, _ *repository.Container, lib model.Library, visibility MediaVisibility) bool {
	return LibraryIDAllowed(visibility, lib.ID)
}
