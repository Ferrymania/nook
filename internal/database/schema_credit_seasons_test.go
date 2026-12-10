package database

import (
	"github.com/Ferrymania/nook/internal/model"
	"github.com/Ferrymania/nook/internal/testutil"
	"gorm.io/gorm"
	"testing"
)

func TestSeedIndexedCreditSeasonsPreservesLegacyCast(t *testing.T) {
	db, err := testutil.Open(t, &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.Media{}, &model.EmbyWorkPeople{}, &model.Setting{}); err != nil {
		t.Fatal(err)
	}
	for i, season := range []int{1, 2} {
		if err := db.Create(&model.Media{Title: "Show", SeasonNum: season, TMDbID: 7, EpisodeNum: 1}).Error; err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			if err := db.Create(&model.EmbyWorkPeople{SourceKey: "tmdb:7:tv", People: []map[string]any{{"Name": "Actor"}}}).Error; err != nil {
				t.Fatal(err)
			}
		}
		if err := seedIndexedCreditSeasons(db); err != nil {
			t.Fatal(err)
		}
	}
	var old model.EmbyWorkPeople
	if err := db.First(&old).Error; err != nil {
		t.Fatal(err)
	}
	if len(old.IndexedSeasons) != 1 || old.IndexedSeasons[0] != 1 || len(old.People) != 1 || old.People[0]["Name"] != "Actor" {
		t.Fatalf("legacy snapshot: %#v", old)
	}
}
