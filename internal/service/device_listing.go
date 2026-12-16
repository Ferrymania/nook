package service

import (
	"context"
	"fmt"
	"sort"
	"time"

	"gorm.io/gorm/clause"

	"github.com/Ferrymania/nook/internal/model"
)

// KickDevice marks a device as kicked so the next request from it is rejected
// (the client must log in again).
func (s *DeviceService) KickDevice(ctx context.Context, userID, deviceID string) error {
	d, err := s.repo.UserDevice.Find(ctx, userID, deviceID)
	if err != nil {
		return err
	}
	if d == nil {
		return fmt.Errorf("device not found")
	}
	err = s.repo.UserDevice.SetKicked(ctx, d.ID, true)
	if err == nil {
		s.sessions.Logout(ctx, userID, deviceID, "")
	}
	return err
}

// LogoutSession only releases the signed-in session. A stale logout must not
// invalidate a newer login with the same device name or cookie.
func (s *DeviceService) LogoutSession(ctx context.Context, userID, id, legacyID string) error {
	if userID == "" || (id == "" && legacyID == "") {
		return nil
	}
	q := s.repo.DB.WithContext(ctx).Where("user_id = ? AND kicked = false", userID)
	if id != "" {
		q = q.Where("id = ?", id)
	} else {
		q = q.Where("device_id = ?", legacyID)
	}
	var d model.UserDevice
	res := q.Limit(1).Find(&d)
	if res.Error != nil || res.RowsAffected == 0 {
		return res.Error
	}
	if err := s.repo.UserDevice.SetKicked(ctx, d.ID, true); err != nil {
		return err
	}
	s.sessions.Logout(ctx, userID, d.DeviceID, "")
	return nil
}

func (s *DeviceService) KickAllDevices(ctx context.Context, userID string) error {
	return s.KickOtherDevices(ctx, userID, "")
}

func (s *DeviceService) KickOtherDevices(ctx context.Context, userID, keepID string) error {
	var rows []model.UserDevice
	q := s.repo.DB.WithContext(ctx).Model(&rows).Where("user_id = ? AND kicked = false", userID)
	if keepID != "" {
		q = q.Where("id <> ?", keepID)
	}
	if err := q.Clauses(clause.Returning{Columns: []clause.Column{{Name: "device_id"}}}).Update("kicked", true).Error; err != nil {
		return err
	}
	for _, row := range rows {
		s.sessions.Logout(ctx, userID, row.DeviceID, "")
	}
	return nil
}

// ListDevices returns the device sessions for a user.
func (s *DeviceService) ListDevices(ctx context.Context, userID string) ([]model.UserDevice, error) {
	rows, err := s.repo.UserDevice.ListByUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	if s.sessions == nil {
		return rows, nil
	}
	now := s.sessions.now()
	byDevice := make(map[string]int, len(rows))
	for i := range rows {
		byDevice[rows[i].DeviceID] = i
	}
	for _, sess := range s.sessions.ListByUser(ctx, userID) {
		online := sess.LastActivityAt.After(now.Add(-realtimeSessionOnlineTTL))
		deviceID := firstNonEmptyString(sess.BrowserDeviceID, sess.DeviceID)
		if deviceID == "" {
			deviceID = sessionDeviceKey(sess)
		}
		idx, ok := byDevice[deviceID]
		if ok && rows[idx].Kicked {
			continue
		}
		if ok && rows[idx].Browser {
			row := &rows[idx]
			if sess.LastActivityAt.After(row.LastSeenAt) {
				row.LastSeenAt = sess.LastActivityAt
				row.LastIP = firstNonEmptyString(sess.RemoteEndPoint, row.LastIP)
			}
			row.LastPlayAt = latestOptionalTime(row.LastPlayAt, sess.LastPlaybackAt)
			row.Realtime = true
			row.Online = row.Online || online
			row.Playing = row.Playing || (sess.IsPlaying && online)
			continue
		}
		if ok {
			if sess.LastActivityAt.After(rows[idx].LastSeenAt) {
				rows[idx].LastSeenAt = sess.LastActivityAt
			}
			if sess.DeviceName != "" {
				rows[idx].DeviceName = sess.DeviceName
			}
			if sess.Client != "" {
				rows[idx].Client = sess.Client
			}
			if sess.RemoteEndPoint != "" {
				rows[idx].LastIP = sess.RemoteEndPoint
			}
			if sess.LastPlaybackAt != nil {
				rows[idx].LastPlayAt = sess.LastPlaybackAt
			}
			rows[idx].Realtime = true
			rows[idx].Online = online
			rows[idx].Playing = sess.IsPlaying && online
			continue
		}
		row := model.UserDevice{
			UserID:      userID,
			DeviceID:    deviceID,
			DeviceName:  sess.DeviceName,
			Client:      sess.Client,
			Fingerprint: fingerprint(sess.Client, sess.DeviceName),
			LastIP:      sess.RemoteEndPoint,
			FirstSeenAt: sess.LastActivityAt,
			LastSeenAt:  sess.LastActivityAt,
			LastPlayAt:  sess.LastPlaybackAt,
			Realtime:    true,
			Online:      online,
			Playing:     sess.IsPlaying && online,
			Browser:     sess.Client == BrowserClientName || (sess.DeviceName == "Web" && sess.Client == "Web"),
		}
		row.ID = "rt:" + sess.ID
		rows = append(rows, row)
		byDevice[row.DeviceID] = len(rows) - 1
	}
	sort.SliceStable(rows, func(i, j int) bool {
		return rows[i].LastSeenAt.After(rows[j].LastSeenAt)
	})
	return rows, nil
}

func latestOptionalTime(a, b *time.Time) *time.Time {
	if a == nil {
		return b
	}
	if b != nil && b.After(*a) {
		return b
	}
	return a
}

// IsDeviceKicked reports whether a (user, device) pair was kicked and should be
// forced to re-authenticate.
func (s *DeviceService) IsDeviceKicked(ctx context.Context, userID, deviceID string) bool {
	return s.IsTerminalKicked(ctx, userID, deviceID, "", "")
}

// IsTerminalKicked reports whether a request belongs to a kicked terminal.
func (s *DeviceService) IsTerminalKicked(ctx context.Context, userID, deviceID, deviceName, client string) bool {
	if userID == "" {
		return false
	}
	if deviceID == "" {
		deviceID = "fp-" + fingerprint(client, deviceName)
	}
	d, err := s.repo.UserDevice.Find(ctx, userID, deviceID)
	return err == nil && d != nil && d.Kicked
}
