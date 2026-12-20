package service

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"go.uber.org/zap"

	"github.com/Ferrymania/nook/internal/model"
)

func TestSchedulerRunNowAsyncSurvivesCallerCancellation(t *testing.T) {
	scheduler := NewSchedulerService(zap.NewNop(), nil, nil, nil, "")
	started := make(chan struct{})
	release := make(chan struct{})
	finished := make(chan struct{})
	scheduler.jobs = []*scheduledJob{{
		name:     "test_job",
		interval: time.Minute,
		run: func(ctx context.Context) error {
			close(started)
			defer close(finished)
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-release:
				return nil
			}
		},
	}}

	ctx, cancel := context.WithCancel(t.Context())
	if err := scheduler.RunNowAsync(ctx, "test_job"); err != nil {
		t.Fatalf("run now async: %v", err)
	}
	<-started
	cancel()
	select {
	case <-finished:
		t.Fatal("manual scheduled job was canceled with the HTTP caller context")
	case <-time.After(50 * time.Millisecond):
	}
	close(release)
	select {
	case <-finished:
	case <-time.After(time.Second):
		t.Fatal("manual scheduled job did not finish after release")
	}
	var status []JobStatus
	deadline := time.Now().Add(time.Second)
	for {
		status = scheduler.Status()
		if len(status) == 1 && !status[0].Running {
			break
		}
		if time.Now().After(deadline) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if len(status) != 1 || status[0].Running || status[0].LastErr != "" {
		t.Fatalf("unexpected status after async run: %+v", status)
	}
}

func TestSchedulerRunNowAsyncRejectsDuplicateRun(t *testing.T) {
	scheduler := NewSchedulerService(zap.NewNop(), nil, nil, nil, "")
	started := make(chan struct{})
	release := make(chan struct{})
	scheduler.jobs = []*scheduledJob{{
		name:     "test_job",
		interval: time.Minute,
		run: func(ctx context.Context) error {
			close(started)
			<-release
			return nil
		},
	}}

	if err := scheduler.RunNowAsync(t.Context(), "test_job"); err != nil {
		t.Fatalf("first run now async: %v", err)
	}
	<-started
	if err := scheduler.RunNowAsync(t.Context(), "test_job"); !errors.Is(err, ErrSchedulerJobAlreadyRunning) {
		t.Fatalf("duplicate run error = %v, want %v", err, ErrSchedulerJobAlreadyRunning)
	}
	close(release)
}

func TestSchedulerStartDoesNotRegisterSubscriptionPullJob(t *testing.T) {
	scheduler := NewSchedulerService(zap.NewNop(), nil, nil, nil, "")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	scheduler.Start(ctx)
	defer scheduler.Stop()

	for _, status := range scheduler.Status() {
		if strings.Contains(status.Name, "subscription") {
			t.Fatalf("scheduler registered subscription job %q; subscriptions must be owned by SubscriptionService only", status.Name)
		}
	}
}

func TestSchedulerStartDoesNotRegisterRetiredJobs(t *testing.T) {
	scheduler := NewSchedulerService(zap.NewNop(), nil, nil, nil, "")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	scheduler.Start(ctx)
	defer scheduler.Stop()

	for _, name := range []string{"organize_source", "library_scan"} {
		if err := scheduler.RunNow(ctx, name); !errors.Is(err, ErrSchedulerJobNotFound) {
			t.Errorf("run retired job %q: got %v, want ErrSchedulerJobNotFound", name, err)
		}
	}
}

func TestSchedulerCleansOnlyExpiredRefreshTokensDaily(t *testing.T) {
	ctx := t.Context()
	tokens, repos, db := newRotationTestService(t)
	user := seedRotationUser(t, repos)
	pair, err := tokens.IssuePair(ctx, user)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	rows := []model.RefreshToken{
		{UserID: user.ID, TokenHash: "expired", ExpiresAt: now.Add(-time.Hour)},
		{UserID: user.ID, TokenHash: "expired-revoked", ExpiresAt: now.Add(-time.Hour), Revoked: true},
		{UserID: user.ID, TokenHash: "revoked", ExpiresAt: now.Add(time.Hour), Revoked: true},
	}
	if err := db.Create(&rows).Error; err != nil {
		t.Fatal(err)
	}

	scheduler := NewSchedulerService(zap.NewNop(), repos, nil, nil, "")
	scheduler.tokens = tokens
	scheduler.Start(ctx)
	defer scheduler.Stop()
	job := scheduler.jobByName("refresh_token_cleanup")
	if job == nil || job.interval != 24*time.Hour {
		t.Fatal("expected a daily refresh token cleanup job")
	}
	if err := scheduler.RunNow(ctx, job.name); err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		got, err := repos.RefreshToken.FindByHash(ctx, row.TokenHash)
		if err != nil || (got != nil) != row.ExpiresAt.After(now) {
			t.Fatalf("token %q: present=%t, err=%v", row.TokenHash, got != nil, err)
		}
	}
	if _, err := tokens.Refresh(ctx, pair.RefreshToken); err != nil {
		t.Fatalf("valid session could not refresh after cleanup: %v", err)
	}
}

func TestSchedulerLoopWaitsIntervalAfterSlowRun(t *testing.T) {
	scheduler := NewSchedulerService(zap.NewNop(), nil, nil, nil, "")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	var runs atomic.Int32
	job := &scheduledJob{
		name:     "slow",
		interval: 25 * time.Millisecond,
		run: func(ctx context.Context) error {
			runs.Add(1)
			time.Sleep(50 * time.Millisecond)
			return nil
		},
	}

	done := make(chan struct{})
	go func() {
		scheduler.loopWithInitialDelay(ctx, job, time.Millisecond)
		close(done)
	}()
	time.Sleep(120 * time.Millisecond)
	cancel()
	select {
	case <-done:
	case <-time.After(250 * time.Millisecond):
		t.Fatal("scheduler loop did not stop")
	}
	if got := runs.Load(); got > 2 {
		t.Fatalf("slow job ran %d times; scheduler should not catch up missed ticks", got)
	}
}
