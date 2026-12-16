package service

import (
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"go.uber.org/zap"
)

func limitRequest(user, device, media string) PlaybackRequest {
	return PlaybackRequest{PlaybackTerminal: PlaybackTerminal{UserID: user, DeviceID: device}, MediaID: media}
}

func admitForTest(t *testing.T, s *SessionTrackerService, r PlaybackRequest) func(bool) {
	t.Helper()
	finish, err := s.AdmitPlayback(r, false)
	if err != nil || finish == nil {
		t.Fatalf("admit %+v: %v", r, err)
	}
	return finish
}

func checkLimit(t *testing.T, s *SessionTrackerService, r PlaybackRequest, want error) {
	t.Helper()
	if finish, err := s.AdmitPlayback(r, true); err != want || finish != nil {
		t.Fatalf("check %+v: got %v, want %v", r, err, want)
	}
}

func TestPlaybackLimitAtomicStart(t *testing.T) {
	s := NewSessionTrackerService(zap.NewNop())
	s.ApplyPlaybackLimit(SettingAntiShareEnabled, "true")
	var started atomic.Int32
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range 32 {
		wg.Go(func() {
			<-start
			finish, err := s.AdmitPlayback(limitRequest("u", fmt.Sprint(i), "a"), false)
			if err == nil {
				started.Add(1)
				finish(true)
			} else if err != ErrUserPlaybackLimit {
				t.Errorf("unexpected error %v", err)
			}
		})
	}
	close(start)
	wg.Wait()
	if started.Load() != 1 {
		t.Fatalf("started %d streams, want 1", started.Load())
	}
}

func TestPlaybackLimitSwitchRetryAndExpiry(t *testing.T) {
	s := NewSessionTrackerService(zap.NewNop())
	now := time.Unix(1000, 0)
	s.now = func() time.Time { return now }
	s.ApplyPlaybackLimit(SettingAntiShareEnabled, "true")
	one := limitRequest("u", "web:tab", "one")
	other := limitRequest("u", "emby:tv", "one")
	checkLimit(t, s, one, nil)
	s.ReportPlayback(one, 1, false)
	checkLimit(t, s, other, nil) // neither preflight nor reports allocate
	failed := admitForTest(t, s, one)
	s.ReportPlayback(one, 1, false)
	failed(false)
	checkLimit(t, s, other, nil)
	a := admitForTest(t, s, one)
	b := admitForTest(t, s, one)
	now = now.Add(2 * time.Minute)
	checkLimit(t, s, other, ErrUserPlaybackLimit) // long-lived transfer
	a(true)
	b(false)
	two := one
	two.MediaID = "two"
	switchA, switchB := admitForTest(t, s, two), admitForTest(t, s, two)
	switchA(false)
	switchB(false)
	checkLimit(t, s, other, ErrUserPlaybackLimit)
	admitForTest(t, s, two)(true)
	s.ReportPlayback(one, 5, true)
	checkLimit(t, s, other, ErrUserPlaybackLimit)
	two.SessionID = "playing"
	now = now.Add(80 * time.Second)
	s.ReportPlayback(two, 4, false)
	s.ReportPlayback(two, 3, true)
	stale := two
	stale.SessionID = "previous"
	s.ReportPlayback(stale, 7, true)
	now = now.Add(89 * time.Second)
	checkLimit(t, s, other, ErrUserPlaybackLimit)
	now = now.Add(time.Second)
	checkLimit(t, s, other, nil)
	inFlight := admitForTest(t, s, other)
	s.ReportPlayback(other, 0, true)
	inFlight(true)
	checkLimit(t, s, one, nil)
}

func TestPlaybackLimitsConfigurationAndScopes(t *testing.T) {
	s := NewSessionTrackerService(zap.NewNop())
	first := limitRequest("u", "emby:1", "one")
	second := limitRequest("v", "emby:1", "two")
	third := limitRequest("w", "web:tab", "three")
	l := s.PlaybackLimits()
	if l.Enabled() || l.PerUser != 1 || l.Global != 0 || l.TimeoutSeconds != 90 {
		t.Fatalf("defaults: %+v", l)
	}
	for k, v := range map[string]string{SettingGlobalPlaybackLimit: "-1", SettingPlayWindowSeconds: "10", SettingMaxConcurrentPlay: "1.5", SettingAntiShareEnabled: "nope", "unknown": "true"} {
		if l.Set(k, v) == nil {
			t.Fatalf("accepted %s=%s", k, v)
		}
	}
	if finish, err := s.AdmitPlayback(first, false); err != nil || finish != nil {
		t.Fatal("disabled should bypass tracking")
	}
	s.ApplyPlaybackLimit(SettingGlobalPlaybackLimit, "2")
	s.ApplyPlaybackLimit(SettingAntiShareEnabled, "true")
	admitForTest(t, s, first)(true)
	checkLimit(t, s, limitRequest("u", "web:tab", "two"), ErrUserPlaybackLimit)
	admitForTest(t, s, second)(true)
	checkLimit(t, s, third, ErrGlobalPlaybackLimit)
	checkLimit(t, s, limitRequest("", "guest", "two"), ErrGlobalPlaybackLimit)
	checkLimit(t, s, first, nil)
	s.Logout(t.Context(), "u", "1", "")
	checkLimit(t, s, third, nil)
	s.ApplyPlaybackLimit(SettingAntiShareEnabled, "false")
	if l := s.PlaybackLimits(); l.Enabled() || l.GlobalLimit() != 0 || l.Global != 2 || l.PerUser != 1 {
		t.Fatalf("disabled limits should retain their values: %+v", l)
	}
	if finish, err := s.AdmitPlayback(third, false); err != nil || finish != nil {
		t.Fatal("disabled limits should neither count nor block playback")
	}
	s.ApplyPlaybackLimit(SettingAntiShareEnabled, "true")
	admitForTest(t, s, limitRequest("v", "web:tab", "two"))(true)
	checkLimit(t, s, second, ErrUserPlaybackLimit)
	s.ApplyPlaybackLimit(SettingMaxConcurrentPlay, "0")
	admitForTest(t, s, second)(true)
	checkLimit(t, s, third, ErrGlobalPlaybackLimit)
	s.ApplyPlaybackLimit(SettingGlobalPlaybackLimit, "0")
	checkLimit(t, s, third, nil)
}

func TestPlaybackLimitsPreserveLoginPolicy(t *testing.T) {
	s, repos, userID := newDeviceServiceForTest(t)
	for k, v := range map[string]string{SettingAntiShareEnabled: "true", SettingMaxLoggedClients: "1"} {
		if err := repos.Setting.Set(t.Context(), k, v); err != nil {
			t.Fatal(err)
		}
	}
	s.sessions.ApplyPlaybackLimit(SettingAntiShareEnabled, "true")
	s.RecordPlayback(t.Context(), userID, "one", "TV", "Emby")
	s.RecordPlayback(t.Context(), userID, "two", "Mac", "SenPlayer")
	if u, err := repos.User.FindByID(t.Context(), userID); err != nil || !u.IsActive {
		t.Fatalf("progress disabled account: %v", err)
	}
	if err := s.RecordLogin(t.Context(), userID, "three", "Phone", "Infuse", "127.0.0.1"); err == nil {
		t.Fatal("new device was admitted over limit")
	}
	if u, err := repos.User.FindByID(t.Context(), userID); err != nil || !u.IsActive {
		t.Fatalf("login limit disabled account: %v", err)
	}
}

func TestPlaybackLimitChildIdentity(t *testing.T) {
	if got := childProxyQuery("player_id=tab&media_id=wrong&other=foo", "one"); got != "media_id=one&player_id=tab" {
		t.Errorf("child query %q", got)
	}
}
