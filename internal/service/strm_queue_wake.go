package service

import (
	"context"
	"time"

	"go.uber.org/zap"
)

// Each direction has one worker checking the database or waiting for the next
// batch. It releases the slot before transferring files, so other workers can
// immediately claim more work.
type strmTaskQueue struct {
	name     string
	claiming chan struct{}
	wake     chan struct{}
}

func newStrmTaskQueue(name string) strmTaskQueue {
	return strmTaskQueue{name: name, claiming: make(chan struct{}, 1), wake: make(chan struct{}, 1)}
}

// Called after commit. Buffering preserves a notification arriving between
// the empty claim and the wait; one signal covers any number of queued items.
func (q *strmTaskQueue) notify() {
	select {
	case q.wake <- struct{}{}:
	default:
	}
}

func (q *strmTaskQueue) notifyRetried(count int64, err error) (int64, error) {
	if err == nil && count > 0 {
		q.notify()
	}
	return count, err
}

func nextStrmBatch[T any](ctx context.Context, s *StrmService, q *strmTaskQueue, limit int,
	claim func(context.Context, int) ([]T, *time.Time, error),
) []T {
	select {
	case <-ctx.Done():
		return nil
	case <-s.stopCh:
		return nil
	case q.claiming <- struct{}{}:
	}
	defer func() { <-q.claiming }()

	for {
		select {
		case <-ctx.Done():
			return nil
		case <-s.stopCh:
			return nil
		case <-q.wake: // the claim below covers work already announced
		default:
		}

		rows, nextRetry, err := claim(ctx, limit)
		if err == nil && len(rows) > 0 {
			return rows
		}

		delay := time.Minute
		wake := q.wake
		if err != nil {
			s.log.Warn("claim STRM tasks failed", zap.String("queue", q.name), zap.Error(err))
			delay = 3 * time.Second
			wake = nil // back off even if new tasks are being queued
		} else if nextRetry != nil {
			delay = min(delay, time.Until(*nextRetry))
		}
		select {
		case <-ctx.Done():
			return nil
		case <-s.stopCh:
			return nil
		case <-wake:
		case <-time.After(delay):
		}
	}
}
