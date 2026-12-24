package database

import (
	"strings"
	"testing"

	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/Ferrymania/nook/internal/model"
	"github.com/Ferrymania/nook/internal/testutil"
)

func TestAutoMigrateCreatesMediaPathUniqueIndex(t *testing.T) {
	db, err := testutil.Open(t, &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := AutoMigrate(db); err != nil {
		t.Fatalf("AutoMigrate: %v", err)
	}

	for name, unique := range map[string]bool{"idx_media_path_hash": true, "idx_media_path": false} {
		var definition string
		if err := db.Raw(`SELECT indexdef FROM pg_indexes WHERE schemaname = current_schema() AND indexname = ?`, name).Scan(&definition).Error; err != nil {
			t.Fatal(err)
		}
		if definition == "" || strings.Contains(definition, "UNIQUE") != unique {
			t.Fatalf("expected %s with unique=%v, got %q", name, unique, definition)
		}
	}

	if err := db.Create(&model.Media{Base: model.Base{ID: "m-1"}, Path: "/media/a.mkv"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.Media{Base: model.Base{ID: "m-2"}, Path: "/media/a.mkv"}).Error; err == nil {
		t.Fatal("a duplicate media path was accepted; the unique constraint is not enforced")
	}
}
