package service

import (
	"context"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Ferrymania/nook/internal/model"
	"gorm.io/gorm"
)

func TestTelegramWorkersSleepAndReload(t *testing.T) {
	t.Parallel()
	f := newTelegramControlFixture(t)
	if err := f.strm.repo.DB.AutoMigrate(&model.TelegramCloudDownload{}, &model.Media{}); err != nil {
		t.Fatal(err)
	}
	bot := f.bot
	ctx, cancel := context.WithCancel(t.Context())
	var workers sync.WaitGroup
	defer func() { cancel(); workers.Wait() }()

	setEnabled := func(value string) {
		t.Helper()
		if err := bot.repo.Setting.Set(ctx, SettingTelegramEnabled, value); err != nil {
			t.Fatal(err)
		}
		bot.ReloadSettings(ctx)
	}
	setEnabled("false")
	// Simulate an unreported terminal result left over from a previous run.
	if _, err := bot.repo.TelegramCloudDownload.Create(ctx, &model.TelegramCloudDownload{
		BotKey: cloudDownloadBotKey("test-token"), ChatID: testTelegramAdminID, MessageID: 123,
		Status: model.CloudDownloadDone, CheckAfter: time.Now().Add(-time.Minute),
	}); err != nil {
		t.Fatal(err)
	}

	var queries, polls, reports atomic.Int32
	count := func(*gorm.DB) { queries.Add(1) }
	db := bot.repo.DB
	if err := db.Callback().Query().After("gorm:query").Register("test:count_queries", count); err != nil {
		t.Fatal(err)
	}
	if err := db.Callback().Row().After("gorm:row").Register("test:count_rows", count); err != nil {
		t.Fatal(err)
	}
	f.onCall = func(method string, body map[string]any) any {
		if method == "editMessageText" {
			reports.Add(1)
		}
		if method == "getUpdates" {
			if body["timeout"] == float64(telegramPollTimeout) {
				polls.Add(1)
				<-ctx.Done() // A new poll requires the old HTTP request to be cancelled.
			}
			return []telegramUpdate{}
		}
		return true
	}
	workers.Go(func() { bot.pollLoop(ctx) })
	workers.Go(func() { bot.mediaNotificationLoop(ctx) })
	workers.Go(func() { bot.telegramCloudDownloadLoop(ctx) })
	// One config read per worker and the existing media cursor.
	waitForCondition(t, 5*time.Second, func() bool { return queries.Load() >= 4 })
	before := queries.Load()
	signalTelegramWorker(bot.mediaWake)
	time.Sleep(50 * time.Millisecond)
	if queries.Load() != before {
		t.Fatal("disabled worker queried the database on a media insert")
	}
	if len(f.snapshot()) != 0 {
		t.Fatal("disabled bot contacted Telegram")
	}
	setEnabled("true")
	waitForCondition(t, 5*time.Second, func() bool { return polls.Load() == 1 && reports.Load() == 1 })
	setEnabled("false")
	setEnabled("true")
	waitForCondition(t, 5*time.Second, func() bool { return polls.Load() == 2 })
}

func TestTelegramMediaWakeAfterIdle(t *testing.T) {
	t.Parallel()
	f := newTelegramMediaFixture(t)
	f.baseline(t)
	ctx, cancel := context.WithCancel(t.Context())
	var worker sync.WaitGroup
	defer func() { cancel(); worker.Wait() }()
	var reads atomic.Int32
	if err := f.bot.repo.DB.Callback().Query().After("gorm:query").Register("test:media_read", func(tx *gorm.DB) {
		if _, ok := tx.Statement.Dest.(*[]model.Media); ok {
			reads.Add(1)
		}
	}); err != nil {
		t.Fatal(err)
	}
	worker.Go(func() { f.bot.mediaNotificationLoop(ctx) })
	waitForCondition(t, 5*time.Second, func() bool { return reads.Load() > 0 })
	c := &Container{Telegram: f.bot, Emby: &EmbyService{}}
	scanner := &ScannerService{repo: f.bot.repo, log: f.bot.log, onCatalogueChange: c.onMediaScanned}
	batch := newLocalMediaWriteBatch(scanner, ctx, &ScanResult{}, 10)
	movie := &model.Media{
		Base:      model.Base{ID: "new-movie", CreatedAt: f.now.Add(-time.Minute)},
		LibraryID: f.lib.ID, Title: "new-movie", Path: filepath.Join(f.lib.Path, "new-movie.strm"), ScrapeStatus: "matched",
	}
	batch.Add(movie.Path, movie)
	batch.Flush()
	if len(c.Emby.catalogue.ready) != 1 {
		t.Fatal("scan did not notify the existing catalogue indexer")
	}
	waitForCondition(t, 5*time.Second, func() bool { return len(f.snapshot()) > 0 })
	if calls := f.snapshot(); len(calls) != 1 || !strings.Contains(calls[0].Payload["text"].(string), "new-movie") {
		t.Fatalf("unexpected notifications: %+v", calls)
	}
}

func TestTelegramMediaSettingsDuringSend(t *testing.T) {
	t.Parallel()
	for _, recipient := range []string{"123", "456"} {
		t.Run(recipient, func(t *testing.T) {
			f := newTelegramMediaFixture(t)
			f.baseline(t)
			f.add(t, "delivered", "matched", f.now.Add(-time.Minute))
			transport := f.bot.client.Transport
			f.bot.client.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
				resp, err := transport.RoundTrip(req)
				// The server has accepted the notification but its cursor is not saved yet.
				if err := f.bot.repo.Setting.Set(req.Context(), SettingTelegramAdminChatID, recipient); err != nil {
					t.Error(err)
				}
				f.bot.ReloadSettings(req.Context())
				return resp, err
			})
			f.step(t, f.now)
			saved, err := f.bot.readMediaNotificationCursor(t.Context())
			if err != nil || saved.MediaID != "delivered" || saved.Destination != telegramMediaDestination(f.bot.config(t.Context())) {
				t.Fatalf("incorrect notification checkpoint: %+v, %v", saved, err)
			}
			if f.step(t, f.now) || len(f.snapshot()) != 1 {
				t.Fatal("a settings save replayed the previous notification")
			}
		})
	}
}

func TestTelegramCloudDownloadWakeDeadlines(t *testing.T) {
	t.Parallel()
	f := newTelegramMediaFixture(t)
	ctx := t.Context()
	tasks := f.bot.repo.TelegramCloudDownload
	key := cloudDownloadBotKey("fake-token")
	now := time.Now().UTC().Truncate(time.Second)
	check := func(want time.Time) {
		t.Helper()
		got, err := f.bot.checkCloudDownloads(ctx)
		if err != nil || !got.Equal(want) {
			t.Fatalf("next wake = %v, %v, want %v", got, err, want)
		}
	}
	add := func(id, status string, created, due time.Time, chat int64, reported bool) {
		t.Helper()
		ok, err := tasks.Create(ctx, &model.TelegramCloudDownload{
			Base: model.Base{ID: id, CreatedAt: created}, BotKey: key, ChatID: chat, Status: status, CheckAfter: due, Reported: reported,
		})
		if err != nil || !ok {
			t.Fatalf("insert %s: %v", id, err)
		}
	}
	add("foreign", model.CloudDownloadTracking, now, now, 42, false)
	add("done", model.CloudDownloadDone, now, now, 123, true)
	add("expired", model.CloudDownloadDraft, now.Add(-time.Hour), now, 42, false)
	check(time.Time{})
	if draft, err := tasks.Find(ctx, "expired"); err != nil || draft != nil {
		t.Fatalf("expired draft still present: %v, %v", draft, err)
	}
	add("tracked", model.CloudDownloadTracking, now, now.Add(time.Hour), 123, true)
	check(now.Add(time.Hour))
	add("draft", model.CloudDownloadDraft, now, now, 123, false)
	check(now.Add(cloudDownloadDraftLifetime))
	add("retry", model.CloudDownloadFailed, now, now.Add(time.Minute), 123, false)
	check(now.Add(time.Minute))
}
