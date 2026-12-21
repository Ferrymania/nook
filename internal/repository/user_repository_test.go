package repository

import (
	"testing"

	"github.com/Ferrymania/nook/internal/model"
	"github.com/Ferrymania/nook/internal/testutil"
)

func TestSessionVersionMatches(t *testing.T) {
	db, err := testutil.Open(t)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.User{}); err != nil {
		t.Fatal(err)
	}
	repo := New(db).User
	user := &model.User{Username: "heartbeat"}
	if err := repo.Create(t.Context(), user); err != nil {
		t.Fatal(err)
	}

	check := func(id string, version int64, want bool) {
		t.Helper()
		got, err := repo.SessionVersionMatches(t.Context(), id, version)
		if err != nil || got != want {
			t.Fatalf("session version %d: got (%v, %v), want %v", version, got, err, want)
		}
	}
	check("missing", 0, false)
	check(user.ID, 0, true)
	if err := repo.UpdateFields(t.Context(), user.ID, map[string]any{"session_version": 1}); err != nil {
		t.Fatal(err)
	}
	check(user.ID, 0, false)
	check(user.ID, 1, true)
	if err := db.Delete(user).Error; err != nil {
		t.Fatal(err)
	}
	check(user.ID, 1, false)
}
