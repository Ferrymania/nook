package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"html"
	"strings"
	"time"

	"go.uber.org/zap"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/Ferrymania/nook/internal/model"
	"github.com/Ferrymania/nook/internal/repository"
)

// DeviceService tracks devices and sessions and enforces anti-sharing limits.
type DeviceService struct {
	log      *zap.Logger
	repo     *repository.Container
	sessions *SessionTrackerService

	// notifyAdmin sends a Telegram message to the configured administrator chat.
	// Wired by the bot service; nil disables notifications.
	notifyAdmin func(ctx context.Context, text string)
}

// NewDeviceService constructs a DeviceService.
func NewDeviceService(log *zap.Logger, repo *repository.Container) *DeviceService {
	return &DeviceService{log: log, repo: repo}
}

// SetAdminNotifier wires the administrator Telegram notification callback.
func (s *DeviceService) SetAdminNotifier(fn func(ctx context.Context, text string)) {
	s.notifyAdmin = fn
}

func (s *DeviceService) SetSessionTracker(tracker *SessionTrackerService) {
	s.sessions = tracker
}

// Clients without a stable device ID fall back to their terminal name.
func fingerprint(client, deviceName string) string {
	terminal := strings.ToLower(strings.TrimSpace(deviceName))
	if terminal == "" {
		terminal = strings.ToLower(strings.TrimSpace(client))
	}
	sum := sha256.Sum256([]byte(terminal))
	return hex.EncodeToString(sum[:])[:16]
}

const BrowserClientName = "Nook Web"

type DeviceLimitError struct{ Count, Limit int }

func (e *DeviceLimitError) Error() string {
	return fmt.Sprintf("已达到登录设备上限（%d/%d），请先在已登录设备的「我的设备」中将其他设备踢下线，或联系管理员。", e.Count, e.Limit)
}

// LoginAdmission runs after password verification and before token issuance.
type LoginAdmission func(ctx context.Context, userID, verifiedHash string) (string, error)

func (s *DeviceService) Admission(device model.UserDevice) LoginAdmission {
	return func(ctx context.Context, userID, verifiedHash string) (string, error) {
		if s == nil {
			return "", nil
		}
		d := device
		d.UserID = userID
		return s.admitLogin(ctx, &d, verifiedHash)
	}
}

func (s *DeviceService) RecordLogin(ctx context.Context, userID, deviceID, deviceName, client, ip string) error {
	_, err := s.admitLogin(ctx, &model.UserDevice{UserID: userID, DeviceID: deviceID, DeviceName: deviceName, Client: client, LastIP: ip}, "")
	return err
}

// Serialize admissions on the user row, including the first login when no device
// row exists yet. A rejected login must leave all existing sessions untouched.
func (s *DeviceService) admitLogin(ctx context.Context, d *model.UserDevice, verifiedHash string) (string, error) {
	if !d.Browser {
		d.Fingerprint = fingerprint(d.Client, d.DeviceName)
		if d.DeviceID == "" {
			d.DeviceID = "fp-" + d.Fingerprint
		}
		if strings.HasPrefix(d.DeviceID, "browser:") {
			return "", errors.New("invalid player device id")
		}
	}
	var user model.User
	err := s.repo.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&user, "id = ?", d.UserID).Error; err != nil {
			return err
		}
		// The password may have changed while this login waited for the user lock.
		if verifiedHash != "" {
			if user.PasswordHash != verifiedHash {
				return ErrInvalidCredentials
			}
			if err := passwordLoginError(&user, time.Now()); err != nil {
				return err
			}
		}
		repos := repository.New(tx)
		now := s.now()
		cfg := loadBotConfig(ctx, repos)
		limited := cfg.AntiShareEnabled && !UserIsProtectedAccount(ctx, repos, &user)
		if cfg.ClientActiveDays < 1 {
			cfg.ClientActiveDays = defaultBotConfig().ClientActiveDays
		}
		if cfg.MaxLoggedClients < 1 {
			cfg.MaxLoggedClients = defaultBotConfig().MaxLoggedClients
		}
		since := now.Add(-time.Duration(cfg.ClientActiveDays) * 24 * time.Hour)
		if limited {
			// Reclaim stale slots on demand. An old token cannot reclaim a slot
			// that has since been allocated to another login.
			if err := tx.Model(&model.UserDevice{}).Where("user_id = ? AND kicked = false AND last_seen_at < ?", d.UserID, since).Update("kicked", true).Error; err != nil {
				return err
			}
		}
		devices := repos.UserDevice
		old, err := devices.Find(ctx, d.UserID, d.DeviceID)
		if err != nil {
			return err
		}
		d.LastSeenAt = now
		if old != nil && !old.Kicked {
			d.ID = old.ID
			updated := tx.Model(old).Where("kicked = false").Updates(map[string]any{
				"device_id": d.DeviceID, "device_name": d.DeviceName, "client": d.Client,
				"fingerprint": d.Fingerprint, "last_ip": d.LastIP, "last_seen_at": now,
			})
			if updated.Error != nil {
				return updated.Error
			}
			if updated.RowsAffected == 0 {
				return errors.New("device session changed during login")
			}
			return nil
		}
		if limited {
			n, err := devices.CountActiveClients(ctx, d.UserID, since)
			if err != nil {
				return err
			}
			if int(n) >= cfg.MaxLoggedClients {
				return &DeviceLimitError{int(n), cfg.MaxLoggedClients}
			}
		}
		// A new row ID invalidates credentials from the previous login.
		if old != nil {
			if err := devices.Delete(ctx, old.ID); err != nil {
				return err
			}
		}
		d.FirstSeenAt = now
		return devices.Create(ctx, d)
	})
	if err != nil {
		if errors.Is(err, ErrInvalidCredentials) || errors.Is(err, ErrUserInactive) || errors.Is(err, ErrUserExpired) {
			return "", err
		}
		var limit *DeviceLimitError
		if errors.As(err, &limit) {
			s.notifyAdminMsg(ctx, fmt.Sprintf("⚠️ 账号 <b>%s</b> 已达到登录设备上限（%d/%d），已拒绝新设备 %s 登录。", html.EscapeString(user.Username), limit.Count, limit.Limit, html.EscapeString(deviceLabel(d.DeviceName, d.Client))))
			return "", err
		}
		if s.log != nil {
			s.log.Warn("device admission failed", zap.Error(err))
		}
		return "", errors.New("暂时无法验证登录设备，请稍后重试")
	}
	return d.ID, nil
}

// RecordPlayback updates the signed-in device. Legacy clients may not yet
// have a device record, so register them under the same limit, never on a kick.
func (s *DeviceService) RecordPlayback(ctx context.Context, userID, deviceID, deviceName, client string, sessionID ...string) {
	var id string
	if len(sessionID) > 0 {
		id = sessionID[0]
	}
	if id == "" {
		if deviceID == "" {
			deviceID = "fp-" + fingerprint(client, deviceName)
		}
		d, err := s.repo.UserDevice.Find(ctx, userID, deviceID)
		if err != nil || (d != nil && d.Kicked) {
			return
		}
		if d == nil {
			d = &model.UserDevice{UserID: userID, DeviceID: deviceID, DeviceName: deviceName, Client: client}
			if _, err := s.admitLogin(ctx, d, ""); err != nil {
				return
			}
		}
		id = d.ID
	}
	now := s.now()
	s.repo.DB.WithContext(ctx).Model(&model.UserDevice{}).
		Where("user_id = ? AND id = ? AND browser = false AND kicked = false", userID, id).
		Updates(map[string]any{"last_seen_at": now, "last_play_at": now})
}

func (s *DeviceService) now() time.Time {
	if s != nil && s.sessions != nil && s.sessions.now != nil {
		return s.sessions.now()
	}
	return time.Now()
}

func (s *DeviceService) notifyAdminMsg(ctx context.Context, text string) {
	if s.notifyAdmin != nil {
		s.notifyAdmin(ctx, text)
	}
}

func deviceLabel(name, client string) string {
	name = strings.TrimSpace(name)
	client = strings.TrimSpace(client)
	switch {
	case name != "" && client != "":
		return name + " / " + client
	case name != "":
		return name
	case client != "":
		return client
	default:
		return "未知设备"
	}
}
