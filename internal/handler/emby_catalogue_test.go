package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/Ferrymania/nook/internal/config"
	"github.com/Ferrymania/nook/internal/middleware"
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

	t.Run("mixed search returns media and people on the same result list", func(t *testing.T) {
		if err := db.Model(&model.Media{}).Where("id IN ?", []string{"a", "a2"}).
			Update("original_name", "Actor Feature").Error; err != nil {
			t.Fatal(err)
		}
		const search = "/emby/Users/user-1/Items?Recursive=true&SearchTerm=Actor&IncludeItemTypes="
		for _, tc := range []struct {
			path  string
			total int
			kinds []string
		}{
			{search + "Movie,Series,Person", 2, []string{"Movie", "Person"}},
			{search + "Movie,Series,Person&Limit=1", 2, []string{"Movie"}},
			{search + "Movie,Series,Person&Limit=1&StartIndex=1", 2, []string{"Person"}},
			{search + "Movie,Series,Person&Limit=1&StartIndex=2", 2, nil},
			{search + "Movie,Person&Limit=1&StartIndex=1", 2, []string{"Person"}},
			{search + "Movie,Series", 1, []string{"Movie"}},
			{search + "Person", 1, []string{"Person"}},
			{"/Items?IncludeItemTypes=Movie,Series,Person&SearchTerm=Actor%20A", 1, []string{"Person"}},
			{"/Items?IncludeItemTypes=Movie,Series,Person&SearchTerm=Restricted", 0, nil},
			{"/Items?IncludeItemTypes=Movie,Series,Person&SearchTerm=Hidden", 0, nil},
			{search + "Movie,Person&ParentId=private", 0, nil},
		} {
			items, total := fetchEpisodeItems(t, router, secret, tc.path)
			if total != tc.total || len(items) != len(tc.kinds) || items == nil {
				t.Errorf("%s: total=%d items=%v, want total=%d types=%v", tc.path, total, items, tc.total, tc.kinds)
				continue
			}
			for i, kind := range tc.kinds {
				if items[i]["Type"] != kind || (kind == "Person" && items[i]["Id"] != actor) {
					t.Errorf("%s: item %d = %v, want %s", tc.path, i, items[i], kind)
				}
			}
		}
	})

	t.Run("web search returns people and links to visible works", func(t *testing.T) {
		const personID = "person~tmdb~18897"
		const similarID = "person~tmdb~1000"
		const people = `[{"Id":"` + personID + `","Name":"成龙","Type":"Actor","PrimaryImageTag":"tmdb:/actor.jpg?p2"}]`
		if err := db.Exec("UPDATE emby_work_people SET people = CAST(? AS jsonb) WHERE source_key IN ?", people, []string{"tmdb:7:movie", "tmdb:7:tv"}).Error; err != nil {
			t.Fatal(err)
		}
		create(&model.EmbyWorkPeople{SourceKey: "media:b", People: []map[string]any{{"Id": similarID, "Name": "张成龙", "Type": "Actor"}}})
		if err := db.Model(&model.Media{}).Where("id IN ?", []string{"a", "a2"}).Update("original_name", "望夫成龙").Error; err != nil {
			t.Fatal(err)
		}

		log := zap.NewNop()
		cfg := &config.Config{Secrets: config.SecretsConfig{TMDbImageProxy: "https://image.example/t/p"}}
		svc := &service.Container{
			Repo: repos, Media: service.NewMediaService(cfg, log, repos),
			Emby: service.NewEmbyService(cfg, log, repos).SetTMDbProvider(service.NewTMDbProvider(cfg, log, nil)),
		}
		api := router.Group("/api", middleware.AuthRequired(secret))
		registerAuthedLibraryRoutes(api, svc)
		registerAuthedMediaRoutes(api, svc)
		registerAuthedSearchRoutes(api, svc)
		request := func(path string, status int, out any) {
			t.Helper()
			req := httptest.NewRequest(http.MethodGet, path, nil)
			req.Header.Set("Authorization", "Bearer "+signedTestToken(t, secret))
			w := httptest.NewRecorder()
			router.ServeHTTP(w, req)
			if w.Code != status {
				t.Fatalf("%s: %d %s", path, w.Code, w.Body.String())
			}
			if out != nil {
				if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
					t.Fatal(err)
				}
			}
		}
		type searchResult struct {
			Items       []model.Media
			Total       int
			People      []service.LibraryPerson
			PeopleTotal int `json:"people_total"`
		}
		search := "/api/media?group_series=1&page_size=1&q=" + url.QueryEscape("成龙")
		var first, second, legacy, hidden, restricted searchResult
		request(search+"&include_people=1", 200, &first)
		request(search+"&include_people=1&page=2", 200, &second)
		request(search, 200, &legacy)
		request("/api/media?group_series=1&include_people=1&q=Hidden", 200, &hidden)
		request("/api/media?group_series=1&include_people=1&q=Restricted", 200, &restricted)
		if first.Total != 1 || len(first.Items) != 1 || first.PeopleTotal != 2 || len(first.People) != 1 ||
			first.People[0].ID != personID || first.People[0].ImageURL != "https://image.example/t/p/w300/actor.jpg" {
			t.Fatalf("mixed search first page = %+v", first)
		}
		if second.PeopleTotal != 2 || len(second.People) != 1 || second.People[0].ID != similarID || len(second.Items) != 0 {
			t.Fatalf("mixed search second page = %+v", second)
		}
		if len(legacy.Items) != 1 || legacy.People != nil || hidden.PeopleTotal != 0 || restricted.PeopleTotal != 0 {
			t.Fatalf("search scope or media-only behavior changed: legacy=%+v hidden=%+v restricted=%+v", legacy, hidden, restricted)
		}
		var works struct {
			Person service.LibraryPerson
			Items  []model.Media
			Total  int
		}
		request("/api/people/"+personID, 200, &works)
		if works.Person.Name != "成龙" || works.Total != 2 || len(works.Items) != 2 {
			t.Fatalf("filmography = %+v", works)
		}
		request("/api/people/"+personID+"?page_size=1&page=2", 200, &works)
		if works.Total != 2 || len(works.Items) != 1 {
			t.Fatalf("paged filmography = %+v", works)
		}
		request("/api/people/person~tmdb~99", 404, nil)
		request("/api/people/person~tmdb~88", 404, nil)

		t.Run("media detail only includes visible indexed actors in billing order", func(t *testing.T) {
			const credits = `[{"Id":"person~tmdb~9","Type":"Director","Name":"Director"},
				{"Id":"person~tmdb~8","Type":"Actor","Name":"Lead","Role":"Hero","PrimaryImageTag":"tmdb:/lead.jpg?p2"},
				{"Id":"person~tmdb~2","Type":"Actor","Name":"Second","Role":"Actor"}]`
			if err := db.Exec("UPDATE emby_work_people SET people = CAST(? AS jsonb) WHERE source_key = 'tmdb:7:movie'", credits).Error; err != nil {
				t.Fatal(err)
			}
			var movie, local, plain service.MediaItem
			request("/api/media/a?include_cast=1", 200, &movie)
			request("/api/media/b?include_cast=1", 200, &local)
			request("/api/media/a", 200, &plain)
			request("/api/media/x?include_cast=1", 404, nil)
			request("/api/media/adult?include_cast=1", 404, nil)
			if len(movie.Cast) != 2 || movie.Cast[0].Role != "Hero" || movie.Cast[0].ImageURL != "https://image.example/t/p/w300/lead.jpg" ||
				movie.Cast[1].Name != "Second" || movie.Cast[1].Role != "" || len(local.Cast) != 1 || local.Cast[0].ID != similarID || plain.Cast != nil {
				t.Fatalf("cast: movie=%+v local=%+v plain=%+v", movie.Cast, local.Cast, plain.Cast)
			}
		})

		t.Run("series details return the TV cast once and only on request", func(t *testing.T) {
			const credits = `[{"Id":"person~tmdb~9","Type":"Director","Name":"Director"},
				{"Id":"person~tmdb~3","Type":"Actor","Name":"TV lead","Role":"Detective"}]`
			if err := db.Exec("UPDATE emby_work_people SET people = CAST(? AS jsonb) WHERE source_key = 'tmdb:7:tv'", credits).Error; err != nil {
				t.Fatal(err)
			}
			var detail, plain struct {
				Items []service.MediaItem
				Cast  []service.LibraryPerson
			}
			const path = "/api/libraries/shows/series/episodes?media_id=s2"
			request(path+"&include_cast=1", 200, &detail)
			request(path, 200, &plain)
			request("/api/libraries/private/series/episodes?media_id=x&include_cast=1", 404, nil)
			var episode service.MediaItem
			request("/api/media/s1?include_cast=1", 200, &episode)
			if len(detail.Cast) != 1 || detail.Cast[0].Role != "Detective" || len(episode.Cast) != 1 ||
				episode.Cast[0] != detail.Cast[0] || len(detail.Items) != 2 || plain.Cast != nil {
				t.Fatalf("series=%+v episode=%+v items=%d plain=%+v", detail.Cast, episode.Cast, len(detail.Items), plain.Cast)
			}
			for _, item := range detail.Items {
				if item.Cast != nil {
					t.Fatalf("cast duplicated on episode %s", item.ID)
				}
			}
		})
	})
}
