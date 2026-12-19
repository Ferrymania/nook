package repository

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"

	"github.com/Ferrymania/nook/internal/model"
)

// UserDeviceRepository persists model.UserDevice records.
type UserDeviceRepository struct{ db *gorm.DB }

// ResolveSession validates a signed session ID. For credentials issued before
// device binding, use a known browser cookie or player ID when available.
func (r *UserDeviceRepository) ResolveSession(ctx context.Context, userID, id, legacyDeviceID string) (string, bool, error) {
	if id == "" && legacyDeviceID == "" {
		return "", true, nil
	}
	q := r.db.WithContext(ctx).Where("user_id = ?", userID)
	if id != "" {
		q = q.Where("id = ?", id)
	} else {
		q = q.Where("device_id = ?", legacyDeviceID)
	}
	var row model.UserDevice
	res := q.Select("id", "kicked", "last_seen_at").Limit(1).Find(&row)
	if res.Error != nil || res.RowsAffected == 0 {
		return "", id == "", res.Error
	}
	if row.Kicked {
		return "", false, nil
	}
	// Regular use keeps the slot active without a write on every request.
	if time.Since(row.LastSeenAt) >= 5*time.Minute {
		res = r.db.WithContext(ctx).Model(&model.UserDevice{}).Where("id = ? AND kicked = false", row.ID).Update("last_seen_at", time.Now())
		return row.ID, res.RowsAffected == 1, res.Error
	}
	return row.ID, true, nil
}

func (r *UserDeviceRepository) Find(ctx context.Context, userID, deviceID string) (*model.UserDevice, error) {
	var d model.UserDevice
	err := r.db.WithContext(ctx).
		Where("user_id = ? AND device_id = ?", userID, deviceID).First(&d).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &d, nil
}

// Create inserts a new device row.
func (r *UserDeviceRepository) Create(ctx context.Context, d *model.UserDevice) error {
	return r.db.WithContext(ctx).Create(d).Error
}

// ListByUser returns all device rows for a user, newest activity first.
func (r *UserDeviceRepository) ListByUser(ctx context.Context, userID string) ([]model.UserDevice, error) {
	var rows []model.UserDevice
	err := r.db.WithContext(ctx).Where("user_id = ?", userID).
		Order("last_seen_at desc").Find(&rows).Error
	return rows, err
}

// Each browser cookie or player device ID has one unique row per account.
func (r *UserDeviceRepository) CountActiveClients(ctx context.Context, userID string, since time.Time) (int64, error) {
	var n int64
	err := r.db.WithContext(ctx).Model(&model.UserDevice{}).
		Where("user_id = ? AND last_seen_at >= ? AND kicked = ?", userID, since, false).
		Count(&n).Error
	return n, err
}

// Delete removes a single device row by primary key.
func (r *UserDeviceRepository) Delete(ctx context.Context, id string) error {
	return r.db.WithContext(ctx).Unscoped().Delete(&model.UserDevice{}, "id = ?", id).Error
}

// DeleteByUser removes every device row for a user (used on account deletion).
func (r *UserDeviceRepository) DeleteByUser(ctx context.Context, userID string) error {
	return r.db.WithContext(ctx).Unscoped().Where("user_id = ?", userID).Delete(&model.UserDevice{}).Error
}

// SetKicked marks a device as kicked (forces re-login on next request).
func (r *UserDeviceRepository) SetKicked(ctx context.Context, id string, kicked bool) error {
	return r.db.WithContext(ctx).Model(&model.UserDevice{}).Where("id = ?", id).
		Update("kicked", kicked).Error
}

// SetKickedByUser marks every device for a user as kicked/un-kicked.
func (r *UserDeviceRepository) SetKickedByUser(ctx context.Context, userID string, kicked bool) error {
	return r.db.WithContext(ctx).Model(&model.UserDevice{}).Where("user_id = ?", userID).
		Update("kicked", kicked).Error
}
