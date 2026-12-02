package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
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

func TestEmbyCatalogueRatingsAndPeople(t *testing.T) {
	db, err := testutil.Open(t, &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err = db.AutoMigrate(model.AllModels()...); err != nil {
		t.Fatal(err)
	}
	create := func(value any) {
		t.Helper()
		if err := db.Create(value).Error; err != nil {
			t.Fatal(err)
		}
	}
	create(&model.User{Base: model.Base{ID: "user-1"}, Username: "tester", PasswordHash: "x", IsActive: true, AllowedLibraryIDs: `["films","shows"]`, PlaybackSettings: `{"content_rating_limit":"TV-14"}`})
	for _, lib := range []model.Library{
		{Base: model.Base{ID: "films"}, Name: "Films", Path: "/films", Type: "movie"},
		{Base: model.Base{ID: "shows"}, Name: "Shows", Path: "/shows", Type: "tv"},
		{Base: model.Base{ID: "private"}, Name: "Private", Path: "/hidden", Type: "movie"},
	} {
		create(&lib)
	}
	const actor = "person~tmdb~7"
	rated := model.NewContentRating("TV-14", "US", "tmdb")
	create(&model.Series{Base: model.Base{ID: "series-s"}, LibraryID: "shows", Title: "Series S", TMDbID: 7, ContentRating: model.NewContentRating("TV-PG", "US", "tmdb")})
	for _, m := range []model.Media{
		{Base: model.Base{ID: "a"}, LibraryID: "films", Title: "Film A", Path: "/films/a.mkv", TMDbID: 7, ContentRating: rated},
		{Base: model.Base{ID: "a2"}, LibraryID: "films", Title: "Film A", Path: "/films/a2.mkv", TMDbID: 7, ContentRating: rated},
		{Base: model.Base{ID: "b"}, LibraryID: "films", Title: "Film B", Path: "/films/b.mkv"},
		{Base: model.Base{ID: "s1"}, LibraryID: "shows", SeriesID: "series-s", Title: "Series S", Path: "/shows/S/Season 1/S01E01.mkv", TMDbID: 7, SeasonNum: 1, EpisodeNum: 1, ContentRating: rated},
		{Base: model.Base{ID: "s2"}, LibraryID: "shows", SeriesID: "series-s", Title: "Series S", Path: "/shows/S/Season 1/S01E02.mkv", TMDbID: 7, SeasonNum: 1, EpisodeNum: 2, ContentRating: rated},
		{Base: model.Base{ID: "adult"}, LibraryID: "films", Title: "Adult film", Path: "/films/adult.mkv", TMDbID: 88, ContentRating: model.NewContentRating("TV-MA", "US", "tmdb")},
		{Base: model.Base{ID: "x"}, LibraryID: "private", Title: "Invisible", Path: "/hidden/x.mkv", TMDbID: 99, ContentRating: model.NewContentRating("R", "US", "tmdb")},
	} {
		create(&m)
	}
	for _, key := range []string{"tmdb:7:movie", "tmdb:7:tv", "tmdb:99:movie", "tmdb:88:movie"} {
		people := []map[string]any{{"Id": actor, "Name": "Actor A", "Type": "Actor", "Role": "Lead"}}
		if key == "tmdb:99:movie" {
			people = append(people, map[string]any{"Id": "person~tmdb~99", "Name": "Hidden", "Type": "Actor"})
		}
		if key == "tmdb:88:movie" {
			people = append(people, map[string]any{"Id": "person~tmdb~88", "Name": "Restricted", "Type": "Actor"})
		}
		create(&model.EmbyWorkPeople{SourceKey: key, People: people})
	}
	repos := repository.New(db)
	const secret = "test-secret"
	cfg := &config.Config{}
	router := gin.New()
	registerEmbyRoutes(router, secret, &service.Container{Repo: repos, Emby: service.NewEmbyService(cfg, zap.NewNop(), repos).SetRuntimeCache(service.NewRuntimeCacheService(cfg))})
	for _, tc := range []struct {
		path     string
		total, n int
	}{
		{"/emby/Items?OfficialRatings=TV-14%7CTV-PG&Limit=1", 2, 1},
		{"/emby/Items?OfficialRatings=TV-14%7CTV-PG&Limit=1&StartIndex=2", 2, 0},
		{"/emby/Items?OfficialRatings=R%7Ctv-14&IncludeItemTypes=Movie", 1, 1},
		{"/emby/Items?HasOfficialRating=false", 1, 1},
		{"/emby/Items?HasOfficialRating=true", 2, 2},
		{"/OfficialRatings", 2, 2},
		{"/OfficialRatings?IncludeItemTypes=Series", 1, 1},
		{"/Items?OfficialRatings=TV-PG&IncludeItemTypes=Series", 1, 1},
		{"/Items?OfficialRatings=TV-PG&IncludeItemTypes=Episode", 0, 0},
		{"/Items?ParentId=series-s&IncludeItemTypes=Episode&OfficialRatings=TV-14", 2, 2},
		{"/Items?OfficialRatings=TV-MA", 0, 0},
		{"/Items?IncludeItemTypes=Person&SearchTerm=Restricted", 0, 0},
		{"/Items?ParentId=" + actor, 2, 2},
		{"/emby/Persons?SearchTerm=actor", 1, 1},
		{"/emby/Persons?ParentId=private", 0, 0},
		{"/emby/Items?PersonIds=" + actor, 2, 2},
		{"/emby/Items?PersonIds=person~tmdb~99", 0, 0},
		{"/emby/Items?Person=Actor%20A&PersonTypes=Actor&OfficialRatings=TV-14", 1, 1},
		{"/emby/Items?Person=Actor%20A&PersonTypes=Director", 0, 0},
	} {
		items, total := fetchEpisodeItems(t, router, secret, tc.path)
		if total != tc.total || len(items) != tc.n {
			t.Errorf("%s: total=%d items=%v", tc.path, total, items)
		}
	}
	get := func(path string, code int, out any) {
		t.Helper()
		r := httptest.NewRequest(http.MethodGet, path, nil)
		r.Header.Set("X-Emby-Token", signedTestToken(t, secret))
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		if w.Code != code {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body.String())
		}
		if out != nil {
			if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
				t.Fatal(err)
			}
		}
	}
	var person map[string]any
	get("/emby/Items/"+actor, 200, &person)
	if person["Id"] != actor || person["Type"] != "Person" {
		t.Fatal(person)
	}
	get("/persons/Actor%20A", 200, &person)
	var groups []struct {
		PersonType string
		Items      []struct{ Name, Type, Role string }
	}
	get("/emby/Persons/"+actor+"/Credits", 200, &groups)
	if len(groups) != 1 || groups[0].PersonType != "Actor" || len(groups[0].Items) != 2 || groups[0].Items[0].Type != "Movie" || groups[0].Items[1].Type != "Series" {
		t.Fatal(groups)
	}
	get("/emby/Persons/person~tmdb~99/Credits", 404, nil)
	get("/emby/Persons/person~tmdb~88/Credits", 404, nil)
}
