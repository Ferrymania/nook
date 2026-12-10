package service

import (
	"context"
	"time"

	"go.uber.org/zap"
)

const catalogueIndexBatchSize = 32

func (e *EmbyService) indexCatalogue(ctx context.Context) {
	nextSweep := time.Now()
	sweeping := false
	for ctx.Err() == nil {
		now := time.Now()
		if !now.Before(nextSweep) {
			nextSweep = now.Add(24 * time.Hour)
			sweeping = true
		}
		due, err := e.runCatalogueJobs(ctx, now)
		if err == nil && sweeping {
			var count int
			count, err = e.indexCataloguePage(ctx, catalogueIndexScope{})
			sweeping = count > 0 || err != nil
		}
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			e.log.Warn("update catalogue indexes", zap.Error(err))
			if !waitForPeopleIndex(ctx, time.Minute) {
				return
			}
			continue
		}
		if sweeping {
			continue
		}
		wake := nextSweep
		if !due.IsZero() && due.Before(wake) {
			wake = due
		}
		timer := time.NewTimer(time.Until(wake))
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-e.catalogue.wake:
			timer.Stop()
		case <-timer.C:
		}
	}
}

type catalogueIndexScope struct {
	ids      []string
	forcedAt map[string]time.Time
}

func (e *EmbyService) runCatalogueJobs(ctx context.Context, now time.Time) (time.Time, error) {
	jobs, next := e.catalogue.take(now)
	if len(jobs) == 0 {
		return next, nil
	}
	var regular catalogueIndexScope
	forced := catalogueIndexScope{forcedAt: make(map[string]time.Time)}
	for _, job := range jobs {
		if job.forcedAt.IsZero() {
			regular.ids = append(regular.ids, job.id)
		} else {
			forced.ids = append(forced.ids, job.id)
			forced.forcedAt[job.id] = job.forcedAt
		}
	}
	for _, scope := range []catalogueIndexScope{forced, regular} {
		if len(scope.ids) == 0 {
			continue
		}
		_, err := e.indexCataloguePage(ctx, scope)
		if err == nil {
			// A provider miss makes file-specific NFOs eligible in this same batch.
			_, err = e.indexPeoplePage(ctx, scope, true)
		}
		if err != nil {
			e.catalogue.restore(jobs)
			return now, err
		}
	}
	// Processing can enqueue new work or delayed retries; check before sleeping.
	return now, nil
}

func (e *EmbyService) indexCataloguePage(ctx context.Context, scope catalogueIndexScope) (int, error) {
	n, err := e.indexPeoplePage(ctx, scope, false)
	if err != nil || e.tmdb == nil {
		return n, err
	}
	if key := e.tmdb.resolveAPIKey(ctx); key != "" {
		m, err := e.indexMovieCollectionPage(ctx, key, scope.ids)
		return n + m, err
	}
	return n, nil
}
