package service

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/Ferrymania/nook/internal/helper"
	"github.com/Ferrymania/nook/internal/model"
)

const (
	telegramMediaCursorKey    = "telegram.media_ingest_cursor"
	telegramMediaSettleTime   = 10 * time.Second
	telegramMediaMetadataWait = 5 * time.Minute
	telegramMediaInitTimeout  = 2 * time.Second
	telegramMediaPassTimeout  = 30 * time.Second
)

// The durable cursor tracks inserts, not metadata updates. Initial startup and
// changes of recipient establish a baseline so an existing library is never
// broadcast as newly imported media. It contains no Bot Token or media URLs.
type telegramMediaCursor struct {
	CreatedAt   time.Time               `json:"created_at"`
	MediaID     string                  `json:"media_id"`
	Destination string                  `json:"destination"`
	SentAhead   []telegramMediaPosition `json:"sent_ahead,omitempty"`
}

func (s *TelegramService) SetMediaNotificationSources(images *ImageProxy, people func(context.Context, *model.Media) []map[string]any) {
	s.images, s.people = images, people
}

// StartMediaNotifications runs before watchers/sync workers can import files.
// All network work happens in one background worker, never on the ingest path.
func (s *TelegramService) StartMediaNotifications(ctx context.Context) {
	if s == nil || s.repo == nil || s.repo.DB == nil || s.repo.Setting == nil {
		return
	}
	s.mediaOnce.Do(func() {
		// Synchronously establish the initial baseline, without sending messages.
		if err := s.initializeMediaNotifications(ctx); err != nil {
			s.warn("telegram media notification initialization failed", "admin", err)
		}
		helper.Go(s.log, "telegram.mediaNotifications", func() { s.mediaNotificationLoop(ctx) })
	})
}

type telegramMediaStep uint8

const (
	mediaDisabled telegramMediaStep = iota
	mediaIdle
	mediaPending
	mediaAdvanced
)

func (s *TelegramService) mediaNotificationLoop(ctx context.Context) {
	for ctx.Err() == nil {
		changed := s.settingsSignal()
		select {
		case <-s.mediaWake: // The upcoming query covers all earlier inserts.
		default:
		}
		step, err := s.processMediaNotification(ctx, time.Now())
		if err != nil {
			s.warn("telegram media notification failed", "admin", err)
			delay := time.Minute
			var apiErr *telegramAPIError
			if errors.As(err, &apiErr) {
				delay = max(delay, time.Duration(apiErr.RetryAfter)*time.Second)
			}
			waitTelegramWorker(ctx, changed, nil, time.Now().Add(delay))
			continue
		}
		switch step {
		case mediaDisabled:
			waitTelegramWorker(ctx, changed, nil, time.Time{})
		case mediaIdle:
			waitTelegramWorker(ctx, changed, s.mediaWake, time.Time{})
		case mediaPending:
			// Metadata and episode grouping can become ready without another insert.
			waitTelegramWorker(ctx, changed, nil, time.Now().Add(telegramMediaSettleTime))
		case mediaAdvanced:
			sleepCtx(ctx, time.Second) // Rate limit even during large imports.
		}
	}
}

func (s *TelegramService) initializeMediaNotifications(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, telegramMediaInitTimeout)
	defer cancel()
	_, _, err := s.mediaNotificationState(ctx, time.Now())
	return err
}

func (s *TelegramService) mediaNotificationState(ctx context.Context, now time.Time) (telegramConfig, telegramMediaCursor, error) {
	s.mediaCursorMu.Lock()
	defer s.mediaCursorMu.Unlock()
	cfg, err := s.loadConfig(ctx)
	if err != nil {
		return cfg, telegramMediaCursor{}, err
	}
	cursor, err := s.mediaNotificationCursor(ctx, cfg, now)
	return cfg, cursor, err
}

func telegramMediaDestination(cfg telegramConfig) string {
	if !cfg.Enabled || cfg.BotToken == "" || cfg.AdminID == "" {
		return ""
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(cfg.BotToken+"\x00"+cfg.AdminID)))
}

func (s *TelegramService) checkMediaNotificationDestination(ctx context.Context, cfg telegramConfig) error {
	current, err := s.loadConfig(ctx)
	if err != nil {
		return err
	}
	if telegramMediaDestination(current) != telegramMediaDestination(cfg) {
		return errors.New("telegram media notification configuration changed")
	}
	return nil
}

func (s *TelegramService) saveMediaNotificationCursor(ctx context.Context, cursor telegramMediaCursor) error {
	raw, err := json.Marshal(cursor)
	if err != nil {
		return err
	}
	return s.repo.Setting.Set(ctx, telegramMediaCursorKey, string(raw))
}

func (s *TelegramService) readMediaNotificationCursor(ctx context.Context) (telegramMediaCursor, error) {
	var cursor telegramMediaCursor
	raw, err := s.repo.Setting.Get(ctx, telegramMediaCursorKey)
	if err == nil && raw != "" {
		err = json.Unmarshal([]byte(raw), &cursor)
	}
	return cursor, err
}

func (s *TelegramService) mediaNotificationCursor(ctx context.Context, cfg telegramConfig, now time.Time) (telegramMediaCursor, error) {
	cursor, err := s.readMediaNotificationCursor(ctx)
	if err != nil {
		return cursor, err
	}
	destination := telegramMediaDestination(cfg)
	if !cursor.CreatedAt.IsZero() && cursor.Destination == destination {
		return cursor, nil
	}
	var latest model.Media
	if err := s.repo.DB.WithContext(ctx).Model(&model.Media{}).
		Select("id", "created_at").Order("created_at DESC, id DESC").Limit(1).Find(&latest).Error; err != nil {
		return cursor, err
	}
	next := telegramMediaCursor{CreatedAt: latest.CreatedAt, MediaID: latest.ID, Destination: destination}
	if latest.ID == "" {
		next.CreatedAt = now.UTC()
		if !cursor.CreatedAt.IsZero() && cursor.MediaID == "" {
			next.CreatedAt = cursor.CreatedAt
		}
	}
	if !next.CreatedAt.Equal(cursor.CreatedAt) || next.MediaID != cursor.MediaID || next.Destination != cursor.Destination || len(cursor.SentAhead) > 0 {
		if err := s.saveMediaNotificationCursor(ctx, next); err != nil {
			return cursor, err
		}
	}
	return next, nil
}

// Keep interleaved rows in order for the delivery cursor. Only fetch another
// page if this batch could be sent now and no quiet gap has been reached.
func (s *TelegramService) collectTelegramSeries(ctx context.Context, lib *model.Library, batch *telegramSeriesBatch, rows []model.Media, limit int, now time.Time) ([]model.Media, error) {
	page, more := rows[1:], len(rows) == limit
	for batch.collect(page, lib) && more && batch.ready(now) {
		last := &rows[len(rows)-1]
		page = nil
		err := s.repo.DB.WithContext(ctx).
			Select("id, created_at, library_id, path, title, year, series_id, tm_db_id, bangumi_id, thetvdb_id, douban_id, season_num, episode_num, episode_fraction, scrape_status").
			Where("(created_at, id) > (?, ?)", last.CreatedAt, last.ID).
			Order("created_at ASC, id ASC").Limit(telegramMediaPageSize).Find(&page).Error
		if err != nil {
			return nil, err
		}
		rows = append(rows, page...)
		more = len(page) == telegramMediaPageSize
	}
	return rows, nil
}

func (s *TelegramService) processMediaNotification(ctx context.Context, now time.Time) (telegramMediaStep, error) {
	ctx, cancel := context.WithTimeout(ctx, telegramMediaPassTimeout)
	defer cancel()
	changed := s.settingsSignal()
	cfg, cursor, err := s.mediaNotificationState(ctx, now)
	if err != nil || cursor.Destination == "" {
		return mediaDisabled, err
	}
	// An in-flight send must not overwrite a new recipient's baseline.
	commit := func(next telegramMediaCursor) (telegramMediaStep, error) {
		s.mediaCursorMu.Lock()
		defer s.mediaCursorMu.Unlock()
		if changed != s.settingsSignal() {
			// Re-saving identical settings must not replay a delivered message.
			saved, err := s.readMediaNotificationCursor(ctx)
			if err != nil || saved.Destination != cursor.Destination || saved.MediaID != cursor.MediaID || !saved.CreatedAt.Equal(cursor.CreatedAt) {
				return mediaIdle, err
			}
		}
		return mediaAdvanced, s.saveMediaNotificationCursor(ctx, next)
	}
	limit := min(len(cursor.SentAhead)+1, telegramMediaPageSize)
	var rows []model.Media
	err = s.repo.DB.WithContext(ctx).Where("(created_at, id) > (?, ?)", cursor.CreatedAt, cursor.MediaID).
		Order("created_at ASC, id ASC").Limit(limit).Find(&rows).Error
	if err != nil {
		return mediaIdle, err
	}
	if len(rows) == 0 {
		return mediaIdle, nil
	}
	// A deleted intervening row can expose already-notified episodes at the
	// head. Advance through those without sending a duplicate message.
	next := advanceTelegramMediaCursor(cursor, rows, nil)
	if next.MediaID != cursor.MediaID || !next.CreatedAt.Equal(cursor.CreatedAt) {
		return commit(next)
	}
	m := rows[0]
	// Let the short insert transaction and its metadata work settle. Pending
	// scrapes get up to five minutes; failed/disabled scraping still notifies
	// using the available metadata rather than blocking the queue forever.
	if now.Before(telegramMediaReadyAt(&m)) {
		return mediaPending, nil
	}
	lib, err := s.repo.Library.FindByID(ctx, m.LibraryID)
	if err != nil {
		return mediaIdle, err
	}
	group := []model.Media{m}
	if lib != nil {
		if m.EpisodeNum > 0 && mediaIsEpisodic(&m, lib) {
			batch := newTelegramSeriesBatch(m, cursor)
			rows, err = s.collectTelegramSeries(ctx, lib, batch, rows, limit, now)
			if err != nil {
				return mediaIdle, err
			}
			if !batch.ready(now) {
				return mediaPending, nil
			}
			group = batch.episodes
			// Prefer a matched episode even if the first file failed to scrape.
			if batch.representative != 0 {
				rep, err := s.repo.Media.FindByID(ctx, group[batch.representative].ID)
				if err != nil {
					return mediaIdle, err
				}
				if rep != nil {
					m = *rep
				}
			}
			series, err := s.repo.Series.FindByID(ctx, seriesMetadataStorageID(scrapedSeriesPublicID(&m, m.Title)))
			if err != nil {
				return mediaIdle, err
			}
			if series != nil {
				m.Title = firstNonEmpty(series.Title, m.Title)
				m.PosterURL = firstNonEmpty(series.PosterURL, m.PosterURL)
				m.Overview = firstNonEmpty(series.Overview, m.Overview)
				if series.Rating > 0 {
					m.Rating = series.Rating
				}
				if series.Year > 0 {
					m.Year = series.Year
				}
			}
			m.CreatedAt = group[len(group)-1].CreatedAt
		}
		var people []map[string]any
		if s.people != nil {
			peopleCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
			people = s.people(peopleCtx, &m)
			cancel()
		}
		caption := formatTelegramMediaNotification(m, *lib, people, group...)
		if err := s.checkMediaNotificationDestination(ctx, cfg); err != nil {
			return mediaIdle, err
		}
		if err := s.sendMediaNotification(ctx, cfg, m.PosterURL, caption); err != nil {
			return mediaIdle, err
		}
	}
	return commit(advanceTelegramMediaCursor(cursor, rows, group))
}
