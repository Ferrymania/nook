// Package service — periodic scheduled jobs.
//
// SchedulerService runs recurring background jobs that keep the
// library up-to-date without operator intervention:
//
//	transcode_cleanup every 24 h   — purge HLS transcode artefacts
//	                                  older than 24 h.
//	refresh_token_cleanup every 24 h — remove expired web refresh tokens.
//	segment_prewarm   every 6 h    — fill IntroDB skip segments for queryable media.
//
// Each job runs at most once at a time (an in-flight run blocks the
// next tick). All work happens on a long-lived background context so
// the operator can keep clicking around the UI while the watchdog runs.
package service

import (
	"context"
	"errors"
	"sync"
	"time"

	"go.uber.org/zap"

	"github.com/Ferrymania/nook/internal/helper"
	"github.com/Ferrymania/nook/internal/repository"
)

// SchedulerService runs the periodic jobs.
type SchedulerService struct {
	log        *zap.Logger
	repo       *repository.Container
	transcoder *TranscoderService
	hub        *Hub
	tasks      *TaskTrackerService
	cacheDir   string

	imagesPolicyProvider func() ImageCachePolicy

	tokens   *TokenService
	segments *MediaSegmentService

	mu     sync.Mutex
	stopCh chan struct{}
	jobs   []*scheduledJob
}

var (
	ErrSchedulerJobNotFound       = errors.New("scheduled job not found")
	ErrSchedulerJobAlreadyRunning = errors.New("scheduled job already running")
)

func (s *SchedulerService) SetTaskTracker(tasks *TaskTrackerService) {
	s.tasks = tasks
}

// ImageCachePolicy 是一次图片缓存清理要用的策略（全部为 0 表示不做任何清理）。
type ImageCachePolicy struct {
	TotalBytes     int64
	OriginalsBytes int64
	OriginalsAge   time.Duration
}

func (s *SchedulerService) SetImageCachePolicyProvider(fn func() ImageCachePolicy) {
	s.imagesPolicyProvider = fn
}

func (s *SchedulerService) imageCachePolicy() ImageCachePolicy {
	if s.imagesPolicyProvider != nil {
		return s.imagesPolicyProvider()
	}
	return ImageCachePolicy{}
}

// scheduledJob is one recurring task.
type scheduledJob struct {
	name     string
	interval time.Duration
	run      func(ctx context.Context) error
	lastRun  time.Time
	lastErr  string
	running  bool
	started  time.Time
}

// NewSchedulerService is the constructor.
func NewSchedulerService(
	log *zap.Logger,
	repo *repository.Container,
	transcoder *TranscoderService,
	hub *Hub,
	cacheDir string,
) *SchedulerService {
	return &SchedulerService{
		log:        log,
		repo:       repo,
		transcoder: transcoder,
		hub:        hub,
		cacheDir:   cacheDir,
		stopCh:     make(chan struct{}),
	}
}

// Start kicks off every job in its own goroutine and returns immediately.
func (s *SchedulerService) Start(ctx context.Context) {
	s.jobs = []*scheduledJob{
		{
			name:     "transcode_cleanup",
			interval: 24 * time.Hour,
			run:      s.jobCleanTranscodeCache,
		},
		{
			name:     "image_cache_cleanup",
			interval: 1 * time.Hour,
			run:      s.jobCleanImageCache,
		},
	}
	if s.tokens != nil {
		s.jobs = append(s.jobs, &scheduledJob{
			name:     "refresh_token_cleanup",
			interval: 24 * time.Hour,
			run:      s.tokens.CleanupExpired,
		})
	}
	// 片头预热只在注入了 Segments 时注册，避免测试跑无转外网任务。
	if s.segments != nil {
		s.jobs = append(s.jobs, &scheduledJob{
			name:     "segment_prewarm",
			interval: segmentPrewarmJobInterval,
			run:      s.jobSegmentPrewarm,
		})
	}
	for _, j := range s.jobs {
		initialDelay := 15 * time.Second
		if j.name == "segment_prewarm" {
			// 片头预热等满一个周期，避开启动时的负载高峰。
			initialDelay = j.interval
		}
		helper.Go(s.log, "scheduler.loop."+j.name, func() { s.loopWithInitialDelay(ctx, j, initialDelay) })
	}
}

// Stop signals every job loop to exit on the next tick.
func (s *SchedulerService) Stop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	select {
	case <-s.stopCh:
		// already closed
	default:
		close(s.stopCh)
	}
}
