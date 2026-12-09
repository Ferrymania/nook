package service

import (
	"testing"
	"time"

	"go.uber.org/zap"
)

func TestPlaybackSessionExpiresDespiteBrowsingActivity(t *testing.T) {
	tracker := NewSessionTrackerService(zap.NewNop())
	now := time.Date(2026, 10, 16, 12, 0, 0, 0, time.UTC)
	tracker.now = func() time.Time { return now }
	tracker.RecordPlayback(t.Context(), "u1", "viewer", "d1", "Mac", "SenPlayer", "", "m1", 100, 200, false)
	now = now.Add(2 * time.Minute)
	tracker.RecordActivity(t.Context(), "u1", "viewer", "d1", "Mac", "SenPlayer", "")
	if got := tracker.ListPlaying(t.Context()); len(got) != 0 {
		t.Fatalf("browsing must not keep playback alive: %#v", got)
	}
	if got := tracker.List(t.Context()); len(got) != 1 {
		t.Fatalf("online session should remain after playback expires: %#v", got)
	}
}

func TestPlaybackSessionPauseHeartbeatResumeAndStop(t *testing.T) {
	tracker := NewSessionTrackerService(zap.NewNop())
	now := time.Date(2026, 10, 16, 12, 0, 0, 0, time.UTC)
	tracker.now = func() time.Time { return now }
	state := PlaybackState{ItemID: "m1", PositionTicks: 100, RuntimeTicks: 200, IsPaused: true}
	tracker.RecordPlaybackState(t.Context(), "u1", "viewer", "d1", "Mac", "SenPlayer", "", state)
	for i := 0; i < 3; i++ {
		now = now.Add(time.Minute)
		tracker.RecordPlaybackState(t.Context(), "u1", "viewer", "d1", "Mac", "SenPlayer", "", state)
	}
	if got := tracker.ListPlaying(t.Context()); len(got) != 1 || !got[0].IsPaused {
		t.Fatalf("pause heartbeats must preserve paused session: %#v", got)
	}
	state.IsPaused = false
	tracker.RecordPlaybackState(t.Context(), "u1", "viewer", "d1", "Mac", "SenPlayer", "", state)
	if got := tracker.ListPlaying(t.Context()); len(got) != 1 || got[0].IsPaused {
		t.Fatalf("resume must clear pause: %#v", got)
	}
	state.Stopped = true
	tracker.RecordPlaybackState(t.Context(), "u1", "viewer", "d1", "Mac", "SenPlayer", "", state)
	if got := tracker.ListPlaying(t.Context()); len(got) != 0 {
		t.Fatalf("stop must remove playback immediately: %#v", got)
	}
}

func TestPlaybackSessionIgnoresDelayedWebReports(t *testing.T) {
	tracker := NewSessionTrackerService(zap.NewNop())
	for _, state := range []PlaybackState{
		{ItemID: "m1", Sequence: 2, IsPaused: true},
		{ItemID: "m1", Sequence: 1},
	} {
		tracker.RecordPlaybackState(t.Context(), "u1", "viewer", "web:s1", "", "Nook Web", "", state)
	}
	if got := tracker.ListPlaying(t.Context()); len(got) != 1 || !got[0].IsPaused {
		t.Fatalf("delayed progress cleared pause: %#v", got)
	}
	for _, state := range []PlaybackState{
		{ItemID: "m1", Sequence: 4, Stopped: true},
		{ItemID: "m1", Sequence: 3},
	} {
		tracker.RecordPlaybackState(t.Context(), "u1", "viewer", "web:s1", "", "Nook Web", "", state)
	}
	if got := tracker.ListPlaying(t.Context()); len(got) != 0 {
		t.Fatalf("delayed progress resurrected stopped playback: %#v", got)
	}
}

func TestActivePlaybackQueuesOneProbePerItem(t *testing.T) {
	tracker := NewSessionTrackerService(zap.NewNop())
	jobs := make(chan playbackProbeRequest, 1)
	tracker.playbackProbes = jobs
	report := func(item string, seq int64, paused, stopped bool) {
		tracker.RecordPlaybackState(t.Context(), "user", "", "device", "", "", "", PlaybackState{
			ItemID: item, Sequence: seq, IsPaused: paused, Stopped: stopped,
		})
	}
	take := func(want string) {
		t.Helper()
		select {
		case req := <-jobs:
			if req.userID != "user" || req.mediaID != want {
				t.Fatalf("unexpected probe request: %#v", req)
			}
		default:
			t.Fatalf("expected a probe request for %q", want)
		}
	}

	tracker.RecordActivity(t.Context(), "user", "", "device", "", "", "")
	report("a", 2, true, false)
	report("a", 1, false, false) // stale report
	report("a", 3, false, true)
	if len(jobs) != 0 {
		t.Fatal("browsing, pause, stale or stopped report queued a probe")
	}
	report("a", 4, false, false)
	take("a")
	report("a", 5, false, false)
	report("a", 6, true, false)
	report("a", 7, false, false)
	if len(jobs) != 0 {
		t.Fatal("progress or resume queued a duplicate probe")
	}
	report("b", 8, false, false)
	report("c", 9, false, false) // queue full until b is taken
	take("b")
	report("c", 10, false, false)
	take("c")
	report("c", 11, false, true)
	report("c", 12, false, false)
	take("c")
}

func TestPlaybackProbeFollowsSelectedEmbyVersion(t *testing.T) {
	tracker := NewSessionTrackerService(zap.NewNop())
	jobs := make(chan playbackProbeRequest, 4)
	tracker.playbackProbes = jobs
	for _, state := range []PlaybackState{
		{ItemID: "movie", MediaSourceID: "4k", IsPaused: true},
		{ItemID: "movie"},
		{ItemID: "movie", MediaSourceID: "1080p"},
		{ItemID: "movie"},
	} {
		tracker.RecordPlaybackState(t.Context(), "u", "", "device", "", "", "", state)
	}
	if len(jobs) != 2 {
		t.Fatalf("expected a job for each selected version, got %d", len(jobs))
	}
	for _, want := range []string{"4k", "1080p"} {
		if req := <-jobs; req.mediaID != want {
			t.Fatalf("probed %q, want selected source %q", req.mediaID, want)
		}
	}
}
