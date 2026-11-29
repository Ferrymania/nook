package handler

import (
	"net/url"
	"testing"

	"github.com/Ferrymania/nook/internal/config"
	"github.com/Ferrymania/nook/internal/model"
	"github.com/Ferrymania/nook/internal/repository"
	"github.com/Ferrymania/nook/internal/service"
	"github.com/Ferrymania/nook/internal/testutil"
	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

func TestEmbyItemsFilterOtherVersionsByProviderID(t *testing.T) {
	db, err := testutil.Open(t, &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.User{}, &model.Library{}, &model.Series{}, &model.Media{}, &model.MediaProbe{}, &model.Favorite{}, &model.PlaybackHistory{}, &model.Setting{}); err != nil {
		t.Fatal(err)
	}
	repos := repository.New(db)
	user := model.User{Base: model.Base{ID: "user-1"}, Username: "tester", PasswordHash: "x", Role: "admin", Tier: "plus", IsActive: true}
	if err := repos.User.Create(t.Context(), &user); err != nil {
		t.Fatal(err)
	}
	library := model.Library{Name: "Films", Path: "/media/films", Type: "movie", Enabled: true}
	if err := repos.Library.Create(t.Context(), &library); err != nil {
		t.Fatal(err)
	}
	rows := []model.Media{
		{Base: model.Base{ID: "film-1080"}, Title: "The Film", Path: "/media/films/Film.1080p.mkv", TMDbID: 10, Width: 1920},
		{Base: model.Base{ID: "film-2160"}, Title: "The Film", Path: "/media/films/Film.2160p.mkv", TMDbID: 10, Width: 3840},
		{Base: model.Base{ID: "different-film"}, Title: "The Film", Path: "/media/films/Other.mkv", TMDbID: 11},
	}
	for i := range rows {
		rows[i].LibraryID = library.ID
		if err := db.Create(&rows[i]).Error; err != nil {
			t.Fatal(err)
		}
	}

	const secret = "test-secret"
	cfg := &config.Config{}
	gin.SetMode(gin.TestMode)
	router := gin.New()
	registerEmbyRoutes(router, secret, &service.Container{
		Repo: repos,
		Emby: service.NewEmbyService(cfg, zap.NewNop(), repos).SetRuntimeCache(service.NewRuntimeCacheService(cfg)),
	})
	const itemsPath = "/emby/Users/user-1/Items?IncludeItemTypes=Movie&Recursive=true&Limit=1"
	if _, total := fetchEpisodeItems(t, router, secret, itemsPath); total < 2 {
		t.Fatalf("expected unfiltered request to see both works, total = %d", total)
	}

	query := itemsPath + "&AnyProviderIdEquals=" + url.QueryEscape("imdb.tt99999,TMDB.10")
	items, total := fetchEpisodeItems(t, router, secret, query)
	if total != 1 || len(items) != 1 || items[0]["Id"] != "film-2160" {
		t.Fatalf("expected one movie with both versions, got total=%d items=%v", total, items)
	}
	sources, ok := items[0]["MediaSources"].([]any)
	if !ok || len(sources) != 2 {
		t.Fatalf("expected both matching sources, got %v", items[0]["MediaSources"])
	}
	if items, total := fetchEpisodeItems(t, router, secret, query+"&StartIndex=1"); len(items) != 0 || total != 1 {
		t.Fatalf("second page should be empty, got total=%d items=%v", total, items)
	}
	if ids, total := fetchEpisodeIDs(t, router, secret, itemsPath+"&AnyProviderIdEquals=tmdb.11"); total != 1 || len(ids) != 1 || ids[0] != "different-film" {
		t.Fatalf("provider IDs must distinguish titles and cached queries, got total=%d ids=%v", total, ids)
	}
	if ids, total := fetchEpisodeIDs(t, router, secret, itemsPath+"&AnyProviderIdEquals=tmdb.10,tmdb.11"); total != 2 || len(ids) != 1 {
		t.Fatalf("any matching provider ID should count before pagination, got total=%d ids=%v", total, ids)
	}
	for _, value := range []string{"tmdb.9999", "tmdb.invalid", "imdb.tt99999"} {
		if items, total := fetchEpisodeItems(t, router, secret, itemsPath+"&AnyProviderIdEquals="+value); len(items) != 0 || total != 0 {
			t.Fatalf("filter %q must not fall back to unfiltered items: total=%d items=%v", value, total, items)
		}
	}
	if ids, total := fetchEpisodeIDs(t, router, secret, "/emby/Items?anyProviderIdEquals=tmdb.11"); total != 1 || len(ids) != 1 || ids[0] != "different-film" {
		t.Fatalf("root lookup should work without a title or recursion, got total=%d ids=%v", total, ids)
	}
}
