package database

import (
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/Ferrymania/nook/internal/model"
	"github.com/Ferrymania/nook/internal/testutil"
)

func TestAutoMigrateEnforcesUniquePlaybackHistory(t *testing.T) {
	db, err := testutil.Open(t)
	if err != nil {
		t.Fatal(err)
	}
	if err := AutoMigrate(db); err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.PlaybackHistory{UserID: "u-1", MediaID: "m-1"}).Error; err != nil {
		t.Fatal(err)
	}
	err = db.Create(&model.PlaybackHistory{UserID: "u-1", MediaID: "m-1"}).Error
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "23505" || pgErr.ConstraintName != "uniq_user_history" {
		t.Fatalf("expected uniq_user_history violation, got %v", err)
	}
}
