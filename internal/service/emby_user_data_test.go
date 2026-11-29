package service

import (
	"testing"

	"github.com/Ferrymania/nook/internal/model"
)

func TestApplyNookUserDataFormatsProgress(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		raw      any
		history  model.PlaybackHistory
		position int64
		played   bool
		percent  float64
		count    int
		preserve any
	}{
		{
			name: "in-progress preserves non-user remote fields only",
			raw: map[string]any{
				"PlayCount":             2,
				"IsFavorite":            true,
				"PlaybackPositionTicks": int64(999),
				"Custom":                "remote-value",
			},
			history:  model.PlaybackHistory{PositionMs: 25_000, DurationMs: 100_000},
			position: 250_000_000,
			played:   false,
			percent:  25,
			count:    0,
			preserve: "remote-value",
		},
		{
			name:     "completed ensures a play count",
			raw:      map[string]any{"PlayCount": 0},
			history:  model.PlaybackHistory{PositionMs: 100_000, DurationMs: 100_000, Completed: true},
			position: 1_000_000_000,
			played:   true,
			percent:  100,
			count:    1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out := applyNookUserData(tt.raw, &tt.history, false)
			if got := out["PlaybackPositionTicks"]; got != tt.position {
				t.Fatalf("PlaybackPositionTicks = %#v, want %d", got, tt.position)
			}
			if got := out["Played"]; got != tt.played {
				t.Fatalf("Played = %#v, want %t", got, tt.played)
			}
			if got := out["PlayedPercentage"]; got != tt.percent {
				t.Fatalf("PlayedPercentage = %#v, want %v", got, tt.percent)
			}
			if got := out["PlayCount"]; got != tt.count {
				t.Fatalf("PlayCount = %#v, want %d", got, tt.count)
			}
			if tt.preserve != nil && out["Custom"] != tt.preserve {
				t.Fatalf("Custom = %#v, want %#v", out["Custom"], tt.preserve)
			}
			if out["IsFavorite"] != false && out["IsFavorite"] != true {
				t.Fatalf("IsFavorite missing: %#v", out)
			}
		})
	}
}

func TestApplyNookUserDataClearsSharedState(t *testing.T) {
	t.Parallel()

	out := applyNookUserData(map[string]any{
		"IsFavorite":            true,
		"PlaybackPositionTicks": int64(42_000_000),
		"Played":                true,
		"PlayedPercentage":      80.0,
		"PlayCount":             3,
		"Key":                   "keep",
	}, nil, false)
	if out["IsFavorite"] != false {
		t.Fatalf("IsFavorite = %#v, want false", out["IsFavorite"])
	}
	if out["PlaybackPositionTicks"] != int64(0) {
		t.Fatalf("PlaybackPositionTicks = %#v, want 0", out["PlaybackPositionTicks"])
	}
	if out["Played"] != false {
		t.Fatalf("Played = %#v, want false", out["Played"])
	}
	if out["PlayedPercentage"] != float64(0) {
		t.Fatalf("PlayedPercentage = %#v, want 0", out["PlayedPercentage"])
	}
	if out["PlayCount"] != 0 {
		t.Fatalf("PlayCount = %#v, want 0", out["PlayCount"])
	}
	if out["Key"] != "keep" {
		t.Fatalf("Key = %#v, want keep", out["Key"])
	}

	fav := applyNookUserData(map[string]any{"IsFavorite": false}, nil, true)
	if fav["IsFavorite"] != true {
		t.Fatalf("favorite overlay IsFavorite = %#v, want true", fav["IsFavorite"])
	}
}
