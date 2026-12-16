package service

import (
	"errors"
	"strconv"
	"strings"
	"time"
)

// PlaybackLimits applies to a single Nook server. Zero caps are unlimited.
type PlaybackLimits struct {
	AntiShare                       bool
	PerUser, Global, TimeoutSeconds int
}

func defaultPlaybackLimits() PlaybackLimits {
	return PlaybackLimits{PerUser: 1, TimeoutSeconds: 90}
}

const SettingGlobalPlaybackLimit = "playback.limit.global"

func (l PlaybackLimits) UserLimit() int {
	if !l.AntiShare {
		return 0
	}
	return l.PerUser
}

func (l PlaybackLimits) GlobalLimit() int {
	if !l.AntiShare {
		return 0
	}
	return l.Global
}

func (l PlaybackLimits) Enabled() bool {
	return l.GlobalLimit() > 0 || l.UserLimit() > 0
}

func IsPlaybackLimitSetting(key string) bool {
	switch key {
	case SettingAntiShareEnabled, SettingMaxConcurrentPlay, SettingPlayWindowSeconds, SettingGlobalPlaybackLimit:
		return true
	}
	return false
}

// Reuse the existing device settings so saved per-user limits survive upgrades.
func (l *PlaybackLimits) Set(key, value string) error {
	if key == SettingAntiShareEnabled {
		enabled, ok := boolSettingValue(value)
		if !ok {
			return errors.New("防共享开关值无效")
		}
		l.AntiShare = enabled
		return nil
	}
	n, err := strconv.Atoi(strings.TrimSpace(value))
	if err != nil || n < 0 {
		return errors.New("播放上限必须为非负整数")
	}
	switch key {
	case SettingMaxConcurrentPlay:
		l.PerUser = n
	case SettingGlobalPlaybackLimit:
		l.Global = n
	case SettingPlayWindowSeconds:
		if n < 15 || n > 86400 {
			return errors.New("异常断开释放时间应为 15 到 86400 秒")
		}
		l.TimeoutSeconds = n
	default:
		return errors.New("未知的并发播放设置")
	}
	return nil
}

func (s *SessionTrackerService) PlaybackLimits() PlaybackLimits {
	if s == nil {
		return defaultPlaybackLimits()
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.limits
}

func (s *SessionTrackerService) ApplyPlaybackLimit(key, value string) {
	if s == nil || !IsPlaybackLimitSetting(key) {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.limits.Set(key, value) != nil {
		return
	}
	if !s.limits.Enabled() {
		clear(s.slots)
	}
}

// A terminal owns at most one slot across seeks, stream variants and episode
// changes. Scope the key by authenticated user as device IDs are not global.
type PlaybackTerminal struct {
	UserID, DeviceID string
}

type PlaybackRequest struct {
	PlaybackTerminal
	MediaID, SourceID, SessionID string
}

type playbackSlot struct {
	mediaID, sessionID string
	seen               time.Time
	sequence           int64
	inFlight           int
	previous           *playbackSlot // Last live stream while a switch is pending.
}

var (
	ErrUserPlaybackLimit   = errors.New("当前账号已达到同时播放上限，请先停止其他设备上的播放")
	ErrGlobalPlaybackLimit = errors.New("全站同时播放数已达上限，请稍后再试")
)

// AdmitPlayback checks and reserves under the same lock. Preflight checks do
// not create/refresh slots. Only active streams and successful responses count.
func (s *SessionTrackerService) AdmitPlayback(r PlaybackRequest, checkOnly bool) (finish func(bool), err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	l := s.limits
	if !l.Enabled() {
		return nil, nil
	}
	now := s.now()
	cutoff := now.Add(-time.Duration(l.TimeoutSeconds) * time.Second)
	userCount := 0
	for k, slot := range s.slots {
		if slot.inFlight == 0 && !slot.seen.After(cutoff) {
			delete(s.slots, k)
			continue
		}
		if k.UserID == r.UserID {
			userCount++
		}
	}
	key := r.PlaybackTerminal
	old := s.slots[key]
	if old == nil {
		if max := l.UserLimit(); r.UserID != "" && max > 0 && userCount >= max {
			return nil, ErrUserPlaybackLimit
		}
		if max := l.GlobalLimit(); max > 0 && len(s.slots) >= max {
			return nil, ErrGlobalPlaybackLimit
		}
	}
	if checkOnly {
		return nil, nil
	}
	slot := old
	if slot == nil || slot.mediaID != r.MediaID ||
		(r.SessionID != "" && slot.sessionID != "" && r.SessionID != slot.sessionID) {
		slot = &playbackSlot{mediaID: r.MediaID, sessionID: r.SessionID}
		if old != nil {
			slot.previous = old
			if old.previous != nil {
				slot.previous = old.previous
			}
		}
		s.slots[key] = slot
	} else if r.SessionID != "" {
		slot.sessionID = r.SessionID
	}
	slot.inFlight++
	return func(ok bool) {
		s.mu.Lock()
		defer s.mu.Unlock()
		slot.inFlight--
		if ok {
			slot.seen = s.now()
			slot.previous = nil
		}
		// An old failed request must not release a newer episode or a parallel
		// successful Range request. Preserve a live stream on failed switches.
		if s.slots[key] == slot && slot.inFlight == 0 && slot.seen.IsZero() {
			delete(s.slots, key)
			if prev := slot.previous; prev != nil && (prev.inFlight > 0 || !prev.seen.IsZero()) {
				s.slots[key] = prev
			}
		}
	}, nil
}

// Playback reports can renew/release an admitted stream, never create one.
// Ignore late reports from previous episodes, sessions or browser requests.
func (s *SessionTrackerService) ReportPlayback(r PlaybackRequest, sequence int64, stopped bool) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	slot := s.slots[r.PlaybackTerminal]
	if slot == nil || (slot.mediaID != r.MediaID && slot.mediaID != r.SourceID) ||
		(slot.sessionID != "" && r.SessionID != "" && slot.sessionID != r.SessionID) ||
		(sequence > 0 && sequence <= slot.sequence) {
		return
	}
	if stopped {
		delete(s.slots, r.PlaybackTerminal)
		return
	}
	if r.SessionID != "" {
		slot.sessionID = r.SessionID
	}
	slot.sequence = sequence
	// A client may announce Playing before the first response succeeds.
	if !slot.seen.IsZero() {
		slot.seen = s.now()
	}
}
