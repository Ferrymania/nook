package service

import (
	"context"
	"time"

	"go.uber.org/zap"
)

type playbackProbeRequest struct {
	userID  string
	mediaID string
}

func (s *MediaProbeService) runPlaybackProbes(ctx context.Context) {
	for ctx.Err() == nil {
		select {
		case <-ctx.Done():
			return
		case req := <-s.playbackProbes:
			if err := s.probeOnPlayback(ctx, req); err != nil && ctx.Err() == nil {
				s.log.Debug("playback media probe failed", zap.String("media_id", req.mediaID), zap.Error(redactSensitiveError(err)))
			}
		}
	}
}

func (s *MediaProbeService) probeOnPlayback(ctx context.Context, req playbackProbeRequest) error {
	m, err := s.repo.Media.FindByID(ctx, req.mediaID)
	if err != nil || m == nil {
		return err
	}
	lib, err := s.repo.Library.FindByID(ctx, m.LibraryID)
	if err != nil || lib == nil || !lib.Enabled || !libraryProbeOnPlaybackEnabled(lib) {
		return err
	}
	user, err := s.repo.User.FindByID(ctx, req.userID)
	if err != nil || user == nil || !user.IsActive || (user.ExpiredAt != nil && time.Now().After(*user.ExpiredAt)) {
		return err
	}
	if !defaultMediaVisibility(user).Allows(m) {
		return nil
	}
	return s.Ensure(ctx, m)
}
