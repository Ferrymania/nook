package service

import (
	"context"

	"go.uber.org/zap"

	"github.com/Ferrymania/nook/internal/model"
)

// 只缓存新入库的 ID。唤醒通知可以合并，大批入库也不阻塞扫描或丢弃待探测的文件。
func (s *MediaProbeService) enqueueScanProbe(id string) {
	if id == "" {
		return
	}
	s.mu.Lock()
	s.scanPending = append(s.scanPending, id)
	s.mu.Unlock()
	select {
	case s.scanWake <- struct{}{}:
	default:
	}
}

func (s *MediaProbeService) runScanProbes(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.scanWake:
		}
		s.mu.Lock()
		ids := s.scanPending
		s.scanPending = nil
		s.mu.Unlock()
		for _, id := range ids {
			if ctx.Err() != nil {
				return
			}
			if err := s.probeOnScan(ctx, id); err != nil && ctx.Err() == nil {
				s.log.Debug("scan media probe failed", zap.String("media_id", id), zap.Error(redactSensitiveError(err)))
			}
		}
	}
}

func (s *MediaProbeService) probeOnScan(ctx context.Context, id string) error {
	// 排队期间文件或库可能已删除，管理员也可能已关闭自动探测。
	var m model.Media
	result := s.repo.DB.WithContext(ctx).Model(&model.Media{}).
		Select("media.id, media.path, media.container, media.strm_url").
		Joins("JOIN libraries l ON l.id = media.library_id AND l.deleted_at IS NULL AND l.enabled AND l.auto_probe").
		Where("media.id = ?", id).Limit(1).Find(&m)
	if result.Error != nil || result.RowsAffected == 0 {
		return result.Error
	}
	return s.Ensure(ctx, &m)
}
