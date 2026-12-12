package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Ferrymania/nook/internal/model"
	"go.uber.org/zap"
)

// 用原来的逐分钟判断作为计算下次执行时间的对照。
func cronMatches(expr string, t time.Time) bool {
	fields := strings.Fields(strings.TrimSpace(expr))
	if len(fields) != 5 {
		return false
	}
	now := []int{t.Minute(), t.Hour(), t.Day(), int(t.Month()), int(t.Weekday())}
	if now[4] == 0 {
		now[4] = 7 // 周日常量统一为 7
	}
	for i, field := range fields {
		if !cronFieldMatches(field, now[i]) {
			return false
		}
	}
	return true
}

func TestNextStrmCron(t *testing.T) {
	t.Parallel()
	after := time.Date(2026, 12, 12, 10, 0, 37, 0, time.FixedZone("UTC+8", 8*3600))
	for _, expr := range []string{"* * * * *", "0 2 * * *", "*/15 9-18 ? * 1-5", "5,20 0 */3 12 7", "0 */6 * * ?", "0 0 1 1 *"} {
		want := after.Truncate(time.Minute).Add(time.Minute)
		for !cronMatches(expr, want) && want.Before(after.AddDate(1, 0, 0)) {
			want = want.Add(time.Minute)
		}
		if got := nextStrmCron(expr, after); !got.Equal(want) {
			t.Errorf("%q: got %v, want %v", expr, got, want)
		}
	}
	if got := nextStrmCron("0 0 29 2 7", after); got.Format("2006-01-02 15:04") != "2032-02-29 00:00" {
		t.Errorf("leap day on Sunday = %v", got)
	}
	for _, expr := range []string{"", "bad", "60 * * * *", "*/0 * * * *", "0 0 31 2 *", "0 0 * * 0"} {
		if got := nextStrmCron(expr, after); !got.IsZero() {
			t.Errorf("impossible schedule %q returned %v", expr, got)
		}
	}
}

func TestStrmCronDaylightSaving(t *testing.T) {
	t.Parallel()
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	// 02:30 does not exist on the spring transition. Both 01:30s do in autumn.
	spring := time.Date(2026, 3, 8, 1, 30, 0, 0, loc)
	if got := nextStrmCron("30 2 * * *", spring); !got.Equal(time.Date(2026, 3, 9, 2, 30, 0, 0, loc)) {
		t.Fatalf("spring gap: got %v", got)
	}
	first := time.Date(2026, 11, 1, 5, 30, 0, 0, time.UTC).In(loc)
	if got := nextStrmCron("30 1 * * *", first); !got.Equal(first.Add(time.Hour)) {
		t.Fatalf("autumn repeat: got %v", got)
	}
}

func TestStrmCronSleepsAndReschedules(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		s := NewStrmService(nil, zap.NewNop(), nil, nil)
		defer s.Stop()
		var reads atomic.Int32
		var paths []model.StrmSyncPath
		list := func(context.Context) ([]model.StrmSyncPath, error) {
			reads.Add(1)
			return paths, nil
		}
		started := make(chan string, 8)
		go s.runCron(t.Context(), list, func(_ context.Context, id, _ string) { started <- id })
		check := func(wantReads int32, wantStarts int) {
			t.Helper()
			synctest.Wait()
			if reads.Load() != wantReads || len(started) != wantStarts {
				t.Fatalf("at %v: reads=%d starts=%d, want %d and %d", time.Now(), reads.Load(), len(started), wantReads, wantStarts)
			}
		}
		check(1, 0)
		time.Sleep(24*time.Hour + 37*time.Second)
		check(1, 0)

		due := time.Now().Truncate(time.Minute).Add(16 * time.Hour)
		path := model.StrmSyncPath{Enabled: true, EnableCron: true, Cron: fmt.Sprintf("%d %d * * *", due.Minute(), due.Hour())}
		path.ID = "first"
		paths = []model.StrmSyncPath{path, {Enabled: false, EnableCron: true, Cron: "* * * * *"}, {Enabled: true, Cron: "* * * * *"}}
		s.notifyCronChanged()
		check(2, 0)
		time.Sleep(time.Until(due) - time.Second)
		check(2, 0)
		time.Sleep(time.Second)
		check(2, 1)
		if id := <-started; id != path.ID {
			t.Fatalf("started unexpected path %q", id)
		}

		path.Cron = "* * * * *"
		paths = []model.StrmSyncPath{path, path}
		paths[1].ID = "second"
		s.notifyCronChanged()
		check(3, 0)
		time.Sleep(time.Minute)
		check(3, 2)
		time.Sleep(time.Minute)
		check(3, 4)
		paths = nil
		s.notifyCronChanged()
		check(4, 4)
		time.Sleep(48 * time.Hour)
		check(4, 4)
	})
}

func TestStrmCronWakeDuringLoadAndRetry(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		s := NewStrmService(nil, zap.NewNop(), nil, nil)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		var reads, starts atomic.Int32
		list := func(context.Context) ([]model.StrmSyncPath, error) {
			switch reads.Add(1) {
			case 1:
				// A save commits while the first query still has the old snapshot.
				s.notifyCronChanged()
				return nil, nil
			case 2:
				return nil, errors.New("temporary query failure")
			}
			return []model.StrmSyncPath{{Enabled: true, EnableCron: true, Cron: "* * * * *"}}, nil
		}
		go s.runCron(ctx, list, func(context.Context, string, string) { starts.Add(1) })
		synctest.Wait()
		time.Sleep(59 * time.Second)
		synctest.Wait()
		if reads.Load() != 2 || starts.Load() != 0 {
			t.Fatal("missed change or retried the failed read too soon")
		}
		time.Sleep(61 * time.Second)
		synctest.Wait()
		if reads.Load() != 3 || starts.Load() != 1 {
			t.Fatalf("after retry: reads=%d, starts=%d", reads.Load(), starts.Load())
		}
		cancel()
		synctest.Wait()
		time.Sleep(time.Hour)
		if starts.Load() != 1 {
			t.Fatal("started after cancellation")
		}
	})
}

func TestStrmCronDelayedWake(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		s := NewStrmService(nil, zap.NewNop(), nil, nil)
		defer s.Stop()
		list := func(context.Context) ([]model.StrmSyncPath, error) {
			return []model.StrmSyncPath{{Enabled: true, EnableCron: true, Cron: "* * * * *"}}, nil
		}
		var starts atomic.Int32
		go s.runCron(t.Context(), list, func(context.Context, string, string) {
			if starts.Add(1) == 1 {
				time.Sleep(3*time.Minute + 10*time.Second)
			}
		})
		synctest.Wait()
		time.Sleep(4*time.Minute + 11*time.Second)
		synctest.Wait()
		if got := starts.Load(); got != 2 {
			t.Fatalf("delayed dispatch: got %d starts, want first run and one catch-up", got)
		}
		time.Sleep(49 * time.Second)
		synctest.Wait()
		if got := starts.Load(); got != 3 {
			t.Fatalf("next dispatch drifted off the minute boundary: got %d starts", got)
		}
	})
}

func TestStrmCronPathChangesAndDispatch(t *testing.T) {
	t.Parallel()
	s := testStrmService(t)
	ctx := t.Context()
	expectWake := func() {
		t.Helper()
		select {
		case <-s.cronChanged:
		default:
			t.Fatal("missing schedule reload after successful write")
		}
	}
	p, err := s.CreateSyncPath(ctx, &model.StrmSyncPath{
		Name: "scheduled", Provider: model.StrmProviderLocal, RemotePath: t.TempDir(), LocalPath: t.TempDir(),
		Enabled: true, EnableCron: true, Cron: "0 2 * * *", SyncMode: model.StrmSyncTypeFull,
	})
	if err != nil {
		t.Fatal(err)
	}
	expectWake()
	original := p.Cron
	p.Cron = "0 4 * * *"
	if _, err := s.UpdateSyncPath(ctx, p.ID, p); err != nil {
		t.Fatal(err)
	}
	expectWake()
	s.startScheduledSync(ctx, p.ID, original)
	if records, err := s.repo.StrmSyncRecord.List(ctx, p.ID, 5); err != nil || len(records) != 0 {
		t.Fatalf("old schedule started a sync: %v, %v", records, err)
	}
	s.startScheduledSync(ctx, p.ID, p.Cron)
	if rec := waitSyncDone(t, s, p.ID, 5*time.Second); rec.SyncType != model.StrmSyncTypeFull || rec.Status != model.StrmSyncRecordDone {
		t.Fatalf("scheduled sync: %+v", rec)
	}
	p.EnableCron = false
	if _, err := s.UpdateSyncPath(ctx, p.ID, p); err != nil {
		t.Fatal(err)
	}
	expectWake()
	s.startScheduledSync(ctx, p.ID, p.Cron)
	if err := s.StartSync(ctx, p.ID, model.StrmSyncTypeIncremental); err != nil {
		t.Fatal(err)
	}
	if rec := waitSyncDone(t, s, p.ID, 5*time.Second); rec.SyncType != model.StrmSyncTypeIncremental || rec.Status != model.StrmSyncRecordDone {
		t.Fatalf("manual sync: %+v", rec)
	}
	if err := s.DeleteSyncPath(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	expectWake()
	s.startScheduledSync(ctx, p.ID, p.Cron)
	if records, err := s.repo.StrmSyncRecord.List(ctx, p.ID, 5); err != nil || len(records) != 2 {
		t.Fatalf("unexpected sync count after disable/delete: %d, %v", len(records), err)
	}
}
