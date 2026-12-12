package service

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Ferrymania/nook/internal/model"
	"go.uber.org/zap"
)

type strmCronJob struct {
	id, expr string
	next     time.Time
}

// 仅在目录配置提交成功后唤醒。一次重读覆盖多次修改。
func (s *StrmService) notifyCronChanged() {
	select {
	case s.cronChanged <- struct{}{}:
	default:
	}
}

func (s *StrmService) cronLoop(ctx context.Context) {
	s.runCron(ctx, s.ListSyncPaths, s.startScheduledSync)
}

func (s *StrmService) runCron(ctx context.Context,
	list func(context.Context) ([]model.StrmSyncPath, error),
	start func(context.Context, string, string),
) {
	var jobs []strmCronJob
	reload := true
	for ctx.Err() == nil {
		select {
		case <-s.stopCh:
			return
		case <-s.cronChanged:
			reload = true
		default:
		}

		// 唤醒延迟或配置变更恰逢整分时，每个已到点的目录只触发一次。
		// 启动前复核最新配置，新增排程只从本次加载时刻向后计算。
		now := time.Now()
		for i := range jobs {
			j := &jobs[i]
			if !j.next.After(now) {
				start(ctx, j.id, j.expr)
				j.next = nextStrmCron(j.expr, now)
			}
		}

		var next time.Time
		if reload {
			paths, err := list(ctx)
			if err != nil {
				if ctx.Err() != nil {
					return
				}
				// 保留现有排程，只在读库失败时定时重试。
				s.log.Warn("load STRM schedules failed", zap.Error(err))
				next = time.Now().Add(time.Minute)
			} else {
				reload = false
				jobs = jobs[:0]
				for _, p := range paths {
					if !p.Enabled || !p.EnableCron {
						continue
					}
					if due := nextStrmCron(p.Cron, now); !due.IsZero() {
						jobs = append(jobs, strmCronJob{id: p.ID, expr: p.Cron, next: due})
					} else {
						s.log.Warn("STRM schedule has no valid run time", zap.String("path_id", p.ID), zap.String("cron", p.Cron))
					}
				}
			}
		}
		for _, j := range jobs {
			if next.IsZero() || j.next.Before(next) {
				next = j.next
			}
		}

		// 无排程时使用 nil 通道，只等待配置变更或退出。
		var timer <-chan time.Time
		if !next.IsZero() {
			timer = time.After(time.Until(next))
		}
		select {
		case <-ctx.Done():
			return
		case <-s.stopCh:
			return
		case <-s.cronChanged:
			reload = true
		case <-timer:
		}
	}
}

func (s *StrmService) startScheduledSync(ctx context.Context, id, expr string) {
	// 与编辑、删除串行，避免旧定时器在关闭排程后仍启动同步。
	s.syncPathMu.Lock()
	defer s.syncPathMu.Unlock()
	if ctx.Err() != nil || s.IsSyncRunning(id) {
		return
	}
	p, err := s.repo.StrmSyncPath.FindByID(ctx, id)
	if err == nil {
		if p == nil || !p.Enabled || !p.EnableCron || p.Cron != expr {
			return
		}
		s.log.Info("strm cron triggered sync", zap.String("path_id", id), zap.String("cron", expr))
		err = s.startSyncPath(ctx, p, nil)
	}
	if err != nil {
		s.log.Warn("strm cron sync start failed", zap.String("path_id", id), zap.Error(err))
	}
}

// nextStrmCron 返回 after 之后第一个匹配的整分钟。保留原有五段规则，
// 日期与星期同时满足，星期日为 7。无有效时间时返回零值。
func nextStrmCron(expr string, after time.Time) time.Time {
	fields := strings.Fields(expr)
	if len(fields) != 5 {
		return time.Time{}
	}
	var allowed [5][60]bool
	for i, bounds := range [5][2]int{{0, 59}, {0, 23}, {1, 31}, {1, 12}, {1, 7}} {
		for n := bounds[0]; n <= bounds[1]; n++ {
			allowed[i][n] = cronFieldMatches(fields[i], n)
		}
		if !slices.Contains(allowed[i][:], true) {
			return time.Time{}
		}
	}

	// 用闰年排除 2 月 30 日等不可能的日期，同时保留 2 月 29 日。
	firstDay := slices.Index(allowed[2][:], true)
	for month := time.January; month <= time.December; month++ {
		if allowed[3][month] && time.Date(2000, month, firstDay, 0, 0, 0, 0, time.UTC).Month() != month {
			allowed[3][month] = false
		}
	}
	if !slices.Contains(allowed[3][:], true) {
		return time.Time{}
	}

	// 公历每 400 年重复。按日、小时跳过不匹配区间，避免无效日期无限搜索。
	limit := after.AddDate(400, 0, 0)
	for t := after.Truncate(time.Minute).Add(time.Minute); t.Before(limit); {
		weekday := int(t.Weekday())
		if weekday == 0 {
			weekday = 7
		}
		advance := 1
		switch {
		case !allowed[3][t.Month()] || !allowed[2][t.Day()] || !allowed[4][weekday]:
			advance = (24-t.Hour())*60 - t.Minute()
		case !allowed[1][t.Hour()]:
			advance = 60 - t.Minute()
		case allowed[0][t.Minute()]:
			return t
		}
		next := t.Add(time.Duration(advance) * time.Minute)
		// 跨夏令时切换时在新偏移量的起点重新判断，避免跳过或虚构当地时间。
		if _, end := t.ZoneBounds(); end.After(t) && end.Before(next) {
			next = end
		}
		t = next
	}
	return time.Time{}
}

// cronFieldMatches 匹配单个 cron 字段。
func cronFieldMatches(field string, value int) bool {
	if field == "*" || field == "?" {
		return true
	}
	for _, item := range strings.Split(field, ",") {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		if strings.HasPrefix(item, "*/") {
			step, err := strconv.Atoi(strings.TrimPrefix(item, "*/"))
			if err != nil || step <= 0 {
				continue
			}
			if value%step == 0 {
				return true
			}
			continue
		}
		if strings.Contains(item, "-") {
			bounds := strings.SplitN(item, "-", 2)
			lo, errLo := strconv.Atoi(strings.TrimSpace(bounds[0]))
			hi, errHi := strconv.Atoi(strings.TrimSpace(bounds[1]))
			if errLo == nil && errHi == nil && lo <= hi && value >= lo && value <= hi {
				return true
			}
			continue
		}
		n, err := strconv.Atoi(item)
		if err == nil && n == value {
			return true
		}
	}
	return false
}
