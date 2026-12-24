package database

import (
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ferrymania/nook/internal/config"
	"github.com/Ferrymania/nook/internal/model"
	"github.com/Ferrymania/nook/internal/testutil"
	"gorm.io/gorm"
)

func TestOpenRequiresConfig(t *testing.T) {
	db, err := Open(nil, nil)
	if err == nil {
		t.Fatal("expected nil config to return an error")
	}
	if db != nil {
		t.Fatal("db should be nil when config is missing")
	}
	if !strings.Contains(err.Error(), "database config") {
		t.Fatalf("error = %v, want database config message", err)
	}
}

func TestEnsurePerformanceIndexesCreatesHotPathIndexes(t *testing.T) {
	db, err := testutil.Open(t, &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.Media{}, &model.Favorite{}, &model.PlaybackHistory{}, &model.MediaSegmentTask{}); err != nil {
		t.Fatal(err)
	}
	if err := ensurePerformanceIndexes(db); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{
		"idx_segment_tasks_active_time",
		"idx_media_library_created_active",
		"idx_media_library_episode_active",
		"idx_favorites_user_media_active",
		"idx_playback_histories_user_media_active",
	} {
		var count int
		if err := db.Raw(`SELECT COUNT(1) FROM pg_indexes WHERE schemaname = current_schema() AND indexname = ?`, name).Scan(&count).Error; err != nil {
			t.Fatal(err)
		}
		if count != 1 {
			t.Fatalf("index %s count = %d, want 1", name, count)
		}
	}
}

// Missing credentials must fail explicitly instead of creating a separate local database.
func TestOpenRequiresPostgresDSN(t *testing.T) {
	for _, kind := range []string{"", "auto", "postgres"} {
		t.Run(kind, func(t *testing.T) {
			cfg := &config.Config{Database: config.DatabaseConfig{Type: kind}}
			db, err := Open(cfg, nil)
			if err == nil || db != nil || !strings.Contains(err.Error(), "database.dsn is required") {
				t.Fatalf("Open() = %v, %v", db, err)
			}
		})
	}
}

func TestOpenRejectsUnsupportedDatabaseEngine(t *testing.T) {
	cfg := &config.Config{Database: config.DatabaseConfig{Type: "unsupported"}}
	db, err := Open(cfg, nil)
	if err == nil || db != nil || !strings.Contains(err.Error(), "supported: postgres") {
		t.Fatalf("Open() = %v, %v", db, err)
	}
}

func TestOpenPostgresConfiguresPool(t *testing.T) {
	dsn := os.Getenv("NOOK_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("requires NOOK_TEST_POSTGRES_DSN")
	}
	cfg := &config.Config{Database: config.DatabaseConfig{Type: "postgres", DSN: dsn, MaxOpenConns: 3, MaxIdleConns: 2}}
	db, err := Open(cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if !isPostgres(db) || pool.Stats().MaxOpenConnections != 3 {
		t.Fatalf("incorrect PostgreSQL pool: %s %+v", db.Name(), pool.Stats())
	}
}

func TestAutoMigrateLeavesExistingDataUntouched(t *testing.T) {
	db, err := testutil.Open(t)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(model.AllModels()...); err != nil {
		t.Fatal(err)
	}
	settings := []model.Setting{
		{Key: "scan.periodic_enabled", Value: "true"},
		{Key: "scan.last_periodic_date", Value: "2026-06-20"},
		{Key: "playback.direct_only", Value: "false"},
	}
	if err := db.Create(&settings).Error; err != nil {
		t.Fatal(err)
	}
	lib := model.Library{Name: "Shows", Path: "/tv"}
	if err := db.Create(&lib).Error; err != nil {
		t.Fatal(err)
	}
	episode := model.Media{
		LibraryID: lib.ID, Title: "Show", Path: "/tv/Show/S01E01.strm",
		TMDbID: 7, SeasonNum: 1, EpisodeNum: 1,
		BackdropURL:   "https://image.tmdb.org/t/p/w500/backdrop.jpg",
		ContentRating: model.ContentRating{OfficialRating: "18", RatingCountry: "IE"},
	}
	if err := db.Create(&episode).Error; err != nil {
		t.Fatal(err)
	}
	credits := model.EmbyWorkPeople{SourceKey: "tmdb:7:tv", People: []map[string]any{{"Name": "Actor"}}}
	if err := db.Create(&credits).Error; err != nil {
		t.Fatal(err)
	}
	fetch := model.MediaSegmentFetch{MediaID: episode.ID, Source: "theintrodb", FetchedAt: time.Now(), Found: true}
	if err := db.Create(&fetch).Error; err != nil {
		t.Fatal(err)
	}

	if err := AutoMigrateWithConfig(db, &config.Config{}, nil); err != nil {
		t.Fatal(err)
	}

	var kept []model.Setting
	if err := db.Find(&kept).Error; err != nil {
		t.Fatal(err)
	}
	if len(kept) != len(settings) {
		t.Fatalf("settings changed on startup: %+v", kept)
	}
	for _, want := range settings {
		if !slices.ContainsFunc(kept, func(s model.Setting) bool { return s.Key == want.Key && s.Value == want.Value }) {
			t.Errorf("setting %q changed on startup", want.Key)
		}
	}
	var got model.Media
	if err := db.First(&got, "id = ?", episode.ID).Error; err != nil {
		t.Fatal(err)
	}
	if got.EpisodeStillURL != "" || got.ContentRatingLevel != 0 || got.LibraryRootID != "" || got.RelativePath != "" {
		t.Error("startup backfilled episode artwork, rating or library paths")
	}
	var people model.EmbyWorkPeople
	if err := db.First(&people).Error; err != nil {
		t.Fatal(err)
	}
	if people.IndexedSeasons != nil {
		t.Errorf("startup populated indexed seasons: %v", people.IndexedSeasons)
	}
	for _, table := range []any{&model.LibraryRoot{}, &model.MediaSegmentTask{}} {
		var count int64
		if err := db.Model(table).Count(&count).Error; err != nil {
			t.Fatal(err)
		}
		if count != 0 {
			t.Errorf("startup added %d rows to %T", count, table)
		}
	}
}
