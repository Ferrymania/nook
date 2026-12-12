package repository

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/Ferrymania/nook/internal/model"
)

type TelegramCloudDownloadRepository struct{ db *gorm.DB }

func (r *TelegramCloudDownloadRepository) Create(ctx context.Context, task *model.TelegramCloudDownload) (bool, error) {
	result := r.db.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(task)
	return result.RowsAffected == 1, result.Error
}

func (r *TelegramCloudDownloadRepository) Find(ctx context.Context, id string) (*model.TelegramCloudDownload, error) {
	var task model.TelegramCloudDownload
	err := r.db.WithContext(ctx).First(&task, "id = ?", id).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	return &task, err
}

func (r *TelegramCloudDownloadRepository) Update(ctx context.Context, task *model.TelegramCloudDownload, fields map[string]any) (bool, error) {
	result := r.db.WithContext(ctx).Model(&model.TelegramCloudDownload{}).
		Where("id = ? AND status = ?", task.ID, task.Status).Updates(fields)
	return result.RowsAffected == 1, result.Error
}

func (r *TelegramCloudDownloadRepository) SetResultPage(ctx context.Context, taskID string, page int) error {
	return r.db.WithContext(ctx).Model(&model.TelegramCloudDownload{}).
		Where("id = ?", taskID).Updates(map[string]any{"detail_page": page, "reported": false}).Error
}

func (r *TelegramCloudDownloadRepository) UpdateReport(ctx context.Context, task *model.TelegramCloudDownload, fields map[string]any) error {
	return r.db.WithContext(ctx).Model(&model.TelegramCloudDownload{}).
		Where("id = ? AND updated_at = ?", task.ID, task.UpdatedAt).Updates(fields).Error
}

func (r *TelegramCloudDownloadRepository) pending(ctx context.Context, botKey string, chatID int64) *gorm.DB {
	active := []string{model.CloudDownloadQueued, model.CloudDownloadSubmitting, model.CloudDownloadTracking}
	terminal := []string{model.CloudDownloadDone, model.CloudDownloadFailed}
	return r.db.WithContext(ctx).Model(&model.TelegramCloudDownload{}).
		Where("bot_key = ? AND chat_id = ?", botKey, chatID).
		Where("(status IN ? OR (status IN ? AND reported = false))", active, terminal)
}

func (r *TelegramCloudDownloadRepository) Due(ctx context.Context, botKey string, chatID int64, now time.Time) ([]model.TelegramCloudDownload, error) {
	var tasks []model.TelegramCloudDownload
	err := r.pending(ctx, botKey, chatID).Where("check_after <= ?", now).
		Order("check_after, id").Limit(20).Find(&tasks).Error
	return tasks, err
}

// NextWake includes unreported results and abandoned drafts, even after a restart.
// Draft cleanup, unlike task execution, also covers previous bots and recipients.
func (r *TelegramCloudDownloadRepository) NextWake(ctx context.Context, botKey string, chatID int64, draftLifetime time.Duration) (time.Time, error) {
	var times struct{ Pending, Draft *time.Time }
	pending := r.pending(ctx, botKey, chatID).Select("MIN(check_after)")
	draft := r.db.WithContext(ctx).Model(&model.TelegramCloudDownload{}).
		Where("status = ?", model.CloudDownloadDraft).Select("MIN(created_at)")
	if err := r.db.WithContext(ctx).Raw("SELECT (?) AS pending, (?) AS draft", pending, draft).Scan(&times).Error; err != nil {
		return time.Time{}, err
	}
	if times.Draft != nil {
		expiry := times.Draft.Add(draftLifetime)
		if times.Pending == nil || expiry.Before(*times.Pending) {
			return expiry, nil
		}
	}
	if times.Pending != nil {
		return *times.Pending, nil
	}
	return time.Time{}, nil
}

func (r *TelegramCloudDownloadRepository) DeleteExpiredDrafts(ctx context.Context, before time.Time) error {
	return r.db.WithContext(ctx).Unscoped().Where("status = ? AND created_at <= ?", model.CloudDownloadDraft, before).
		Delete(&model.TelegramCloudDownload{}).Error
}
