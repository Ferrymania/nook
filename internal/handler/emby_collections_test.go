package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/Ferrymania/nook/internal/config"
	"github.com/Ferrymania/nook/internal/middleware"
	"github.com/Ferrymania/nook/internal/model"
	"github.com/Ferrymania/nook/internal/repository"
	"github.com/Ferrymania/nook/internal/service"
	"github.com/Ferrymania/nook/internal/testutil"
	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

func TestEmbyCollectionRoutes(t *testing.T) {
	db, err := testutil.Open(t, &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(model.AllModels()...); err != nil {
		t.Fatal(err)
	}
	public := model.Library{Base: model.Base{ID: "films"}, Name: "Films", Path: "/films", Type: "movie"}
	private := model.Library{Base: model.Base{ID: "private"}, Name: "Private", Path: "/private", Type: "movie"}
	for _, value := range []any{
		&public, &private,
		&model.User{Base: model.Base{ID: "user-1"}, Username: "admin", Role: "admin", PasswordHash: "test", IsActive: true},
		&model.User{Base: model.Base{ID: "viewer"}, Username: "viewer", Role: "user", PasswordHash: "test", IsActive: true, AllowedLibraryIDs: `["films"]`, PlaybackSettings: `{"content_rating_limit":"PG-13"}`},
		&model.Media{Base: model.Base{ID: "a"}, LibraryID: public.ID, Title: "Film A", TMDbID: 1, Path: "/films/a.mkv"},
		&model.Media{Base: model.Base{ID: "a4k"}, LibraryID: public.ID, Title: "Film A", TMDbID: 1, Width: 3840, Path: "/films/a4k.mkv"},
		&model.Media{Base: model.Base{ID: "a-restricted"}, LibraryID: public.ID, Title: "Film A", TMDbID: 1, Path: "/films/a-restricted.mkv", ContentRating: model.NewContentRating("R", "US", "tmdb")},
		&model.Media{Base: model.Base{ID: "b"}, LibraryID: public.ID, Title: "Film B", TMDbID: 2, Path: "/films/b.mkv", ContentRating: model.NewContentRating("R", "US", "tmdb")},
		&model.Media{Base: model.Base{ID: "c"}, LibraryID: public.ID, Title: "Film C", Path: "/films/c.mkv"},
		&model.Media{Base: model.Base{ID: "d"}, LibraryID: private.ID, Title: "Film D", TMDbID: 3, Path: "/private/d.mkv"},
		&model.TMDbMovieCollection{MovieID: 1, CollectionID: 50, Name: "A trilogy", PosterURL: "https://image.tmdb.org/t/p/w500/example.jpg"},
		&model.TMDbMovieCollection{MovieID: 2, CollectionID: 50, Name: "A trilogy"},
		&model.TMDbMovieCollection{MovieID: 3, CollectionID: 60, Name: "One title"},
		&model.TMDbMovieCollection{MovieID: 4, CollectionID: 50, Name: "A trilogy"},
	} {
		if err := db.Create(value).Error; err != nil {
			t.Fatal(err)
		}
	}

	const secret = "test-secret"
	const auto = "boxset~tmdb~50"
	repos := repository.New(db)
	emby := service.NewEmbyService(&config.Config{}, zap.NewNop(), repos)
	router := gin.New()
	registerEmbyRoutes(router, secret, &service.Container{Repo: repos, Emby: emby})
	admin := signedTestToken(t, secret)
	viewer, err := jwt.NewWithClaims(jwt.SigningMethodHS256, middleware.Claims{
		UserID: "viewer", Role: "user", RegisteredClaims: jwt.RegisteredClaims{ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour))},
	}).SignedString([]byte(secret))
	if err != nil {
		t.Fatal(err)
	}
	request := func(method, path, token, body string, want int) []byte {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("X-Emby-Token", token)
		if body != "" {
			r.Header.Set("Content-Type", "application/json")
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s = %d, want %d: %s", method, path, w.Code, want, w.Body.String())
		}
		return w.Body.Bytes()
	}
	items := func(path, token string, want int) []map[string]any {
		t.Helper()
		var envelope struct {
			Items            []map[string]any
			TotalRecordCount int
		}
		if err := json.Unmarshal(request(http.MethodGet, path, token, "", 200), &envelope); err != nil {
			t.Fatal(err)
		}
		if envelope.TotalRecordCount != want {
			t.Fatalf("%s has %d, want %d: %v", path, envelope.TotalRecordCount, want, envelope.Items)
		}
		return envelope.Items
	}

	root := items("/emby/Items?IncludeItemTypes=BoxSet", admin, 1)
	if root[0]["Id"] != auto || root[0]["ImageTags"] == nil {
		t.Fatal(root)
	}
	if image, err := emby.ImageURL(t.Context(), auto, "Primary"); err != nil || image != "https://image.tmdb.org/t/p/w500/example.jpg" {
		t.Fatalf("artwork = %q %v", image, err)
	}
	got := items("/emby/Items?ParentId="+auto+"&Limit=1&StartIndex=1", admin, 2)
	if len(got) != 1 {
		t.Fatal(got)
	}
	items("/emby/Items?IncludeItemTypes=BoxSet", viewer, 0)
	var counts struct{ BoxSetCount int }
	if err := json.Unmarshal(request(http.MethodGet, "/emby/Items/Counts", admin, "", 200), &counts); err != nil || counts.BoxSetCount != 1 {
		t.Fatalf("admin counts = %+v, %v", counts, err)
	}
	if err := json.Unmarshal(request(http.MethodGet, "/emby/Items/Counts", viewer, "", 200), &counts); err != nil || counts.BoxSetCount != 0 {
		t.Fatalf("viewer counts = %+v, %v", counts, err)
	}

	request(http.MethodGet, "/Items/"+auto, viewer, "", 404)
	request(http.MethodPost, "/emby/Collections?Name=Viewer&Ids=a", viewer, "", 403)
	request(http.MethodPost, "/emby/Collections?Name=Invalid&Ids=a,missing", admin, "", 404)
	items("/Items?IncludeItemTypes=BoxSet", admin, 1)
	request(http.MethodPost, "/emby/Collections/"+auto+"/Items?Ids=c", admin, "", 403)

	var created struct{ Id, Name string }
	path := "/emby/Collections?Name=" + url.QueryEscape("My box set") + "&Ids=a,a4k,b,d,c"
	if err := json.Unmarshal(request(http.MethodPost, path, admin, "", 200), &created); err != nil {
		t.Fatal(err)
	}
	listPath := "/emby/items?ParentId=" + created.Id
	items(listPath, admin, 4)
	for _, movie := range items(listPath, viewer, 2) {
		if movie["Name"] == "Film A" && len(movie["MediaSources"].([]any)) != 2 {
			t.Fatalf("a restricted version appeared in the collection: %v", movie["MediaSources"])
		}
	}
	items("/emby/Users/viewer/Views", viewer, 2)
	request(http.MethodPost, "/emby/collections/"+created.Id+"/items?Ids=a4k", admin, "", 200)
	items(listPath, admin, 4)
	request(http.MethodPost, "/emby/collections/"+created.Id+"/items/delete?Ids=a4k", admin, "", 200)
	items(listPath, admin, 3)
	if err := db.Model(&model.Media{}).Where("id = ?", "c").Update("tm_db_id", 9).Error; err != nil {
		t.Fatal(err)
	}
	items(listPath, viewer, 1)
	request(http.MethodPost, "/emby/Items/"+created.Id, admin, `{"Name":"Renamed"}`, 204)
	request(http.MethodDelete, "/emby/Items/"+created.Id, admin, "", 204)
	items("/Items?IncludeItemTypes=BoxSet", admin, 1)
	if movies := items("/Items?IncludeItemTypes=Movie&Recursive=true", admin, 6); len(movies) != 4 {
		t.Fatalf("movie browsing changed: got %d cards", len(movies))
	}

	t.Run("movie library web routes", func(t *testing.T) {
		web := router.Group("/api", middleware.AuthRequired(secret))
		registerAuthedLibraryRoutes(web, &service.Container{Repo: repos, Emby: emby})
		const films = "/api/libraries/films/collections"
		const other = "/api/libraries/private/collections"
		if err := db.Model(&model.Media{}).Where("id IN ?", []string{"a", "a4k"}).
			Updates(map[string]any{"poster_url": "/film-a.jpg", "year": 2000, "genres": "Comedy"}).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.Model(&model.Media{}).Where("id = ?", "b").Update("year", 1998).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.Model(&model.TMDbMovieCollection{}).Where("movie_id = ?", 3).
			Updates(map[string]any{"collection_id": 50, "name": "A trilogy"}).Error; err != nil {
			t.Fatal(err)
		}

		list := func(path, token string, want int) []service.MovieCollectionSummary {
			t.Helper()
			var result []service.MovieCollectionSummary
			if err := json.Unmarshal(request(http.MethodGet, path, token, "", 200), &result); err != nil {
				t.Fatal(err)
			}
			if len(result) != want || result == nil {
				t.Fatalf("%s = %#v, want %d items", path, result, want)
			}
			return result
		}
		detail := func(id, token string) service.LibraryMovieCollection {
			t.Helper()
			var result service.LibraryMovieCollection
			if err := json.Unmarshal(request(http.MethodGet, films+"/"+id, token, "", 200), &result); err != nil {
				t.Fatal(err)
			}
			return result
		}

		request(http.MethodGet, films, "", "", 401)
		request(http.MethodGet, other, viewer, "", 404)
		request(http.MethodGet, films+"/"+auto, viewer, "", 404)
		request(http.MethodGet, other+"/"+auto, admin, "", 404)
		list(other, admin, 0)
		list(films+"?year_min=2020", admin, 0)
		if got := list(films+"?genre=Comedy", admin, 1)[0]; got.ID != auto || got.ChildCount != 2 || !got.Automatic || got.PosterURL == "" {
			t.Fatalf("filtered automatic collection = %+v", got)
		}
		got := detail(auto, admin)
		if got.ChildCount != 2 || len(got.Items) != 2 || got.Items[0].ID != "b" || len(got.Items[1].Versions) != 3 {
			t.Fatalf("collection members were not scoped, ordered and grouped: %+v", got)
		}
		request(http.MethodPost, films, viewer, `{"name":"Viewer","media_ids":["a"]}`, 403)
		request(http.MethodPost, films, admin, `{"name":"Empty","media_ids":[]}`, 400)
		request(http.MethodPost, films, admin, `{"name":"Foreign","media_ids":["d"]}`, 404)
		request(http.MethodPost, films, admin, `{"name":"Manual","media_ids":["a","b"]}`, 204)
		manual := list(films+"?media_id=a4k", viewer, 1)[0]
		if manual.Automatic || manual.Name != "Manual" || manual.ChildCount != 1 || manual.PosterURL != "/film-a.jpg" {
			t.Fatalf("visible manual collection = %+v", manual)
		}
		list(films+"?media_id=a-restricted", viewer, 0)
		request(http.MethodPost, films+"/"+auto+"/items", admin, `{"media_ids":["c"]}`, 403)
		request(http.MethodPost, films+"/"+manual.ID+"/items", admin, `{"media_ids":["d"]}`, 404)
		request(http.MethodPost, films+"/"+manual.ID+"/items", admin, `{"media_ids":["c"]}`, 204)
		request(http.MethodPost, films+"/"+manual.ID+"/items", admin, `{"media_ids":["c"]}`, 204)
		if got := detail(manual.ID, viewer); got.ChildCount != 2 || len(got.Items) != 2 {
			t.Fatalf("manual collection has wrong visible members: %+v", got)
		}
	})
}
