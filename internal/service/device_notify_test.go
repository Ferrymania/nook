package service

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"go.uber.org/zap"

	"github.com/Ferrymania/nook/internal/model"
	"github.com/Ferrymania/nook/internal/repository"
)

func newDeviceServiceForTest(t *testing.T) (*DeviceService, *repository.Container, string) {
	t.Helper()
	repos := repository.New(newServiceTestDB(t))
	const userID = "user-1"
	if err := repos.User.Create(context.Background(), &model.User{
		Base:         model.Base{ID: userID},
		Username:     "tester",
		PasswordHash: "x",
		Role:         "user",
		IsActive:     true,
	}); err != nil {
		t.Fatal(err)
	}
	svc := NewDeviceService(zap.NewNop(), repos)
	svc.SetSessionTracker(NewSessionTrackerService(zap.NewNop()))
	return svc, repos, userID
}

// 移除个人通知后，设备记录和踢下线仍应可用。
func TestDeviceServiceRecordsAndKicksDevices(t *testing.T) {
	t.Parallel()

	svc, _, userID := newDeviceServiceForTest(t)
	svc.RecordLogin(context.Background(), userID, "dev-1", "Phone", "Infuse", "1.2.3.4")
	devices, err := svc.ListDevices(t.Context(), userID)
	if err != nil || len(devices) != 1 || devices[0].DeviceID != "dev-1" {
		t.Fatalf("recorded devices = %+v, error = %v", devices, err)
	}
	if err := svc.KickAllDevices(context.Background(), userID); err != nil {
		t.Fatal(err)
	}
	if !svc.IsDeviceKicked(t.Context(), userID, "dev-1") {
		t.Fatal("kicked device must require re-authentication")
	}
}

func TestDeviceRenameDoesNotWarnOrDisable(t *testing.T) {
	t.Parallel()

	for _, warnings := range []int{0, 3} {
		t.Run(fmt.Sprintf("historical_warnings_%d", warnings), func(t *testing.T) {
			svc, repos, userID := newDeviceServiceForTest(t)
			ctx := t.Context()
			for _, kv := range [][2]string{
				{SettingAntiShareEnabled, "true"},
				{SettingMaxLoggedClients, "1"},
				// A saved value from the removed setting must have no effect.
				{"device.warn_threshold", "0"},
			} {
				if err := repos.Setting.Set(ctx, kv[0], kv[1]); err != nil {
					t.Fatal(err)
				}
			}
			if err := repos.User.UpdateFields(ctx, userID, map[string]any{"share_warnings": warnings}); err != nil {
				t.Fatal(err)
			}
			var adminCalls []string
			svc.SetAdminNotifier(func(_ context.Context, text string) {
				adminCalls = append(adminCalls, text)
			})
			now := time.Now().UTC()
			svc.sessions.now = func() time.Time { return now }
			for _, name := range []string{"Phone-A", "Phone-B", "Phone-C", "Phone-D"} {
				now = now.Add(2 * time.Minute)
				svc.RecordLogin(ctx, userID, "dev-1", name, "Infuse", "1.2.3.4")
			}
			u, err := repos.User.FindByID(ctx, userID)
			if err != nil {
				t.Fatal(err)
			}
			if !u.IsActive || u.ShareWarnings != warnings || u.LastShareWarnAt != nil {
				t.Fatalf("renaming changed account state: active=%v warnings=%d last_warning=%v", u.IsActive, u.ShareWarnings, u.LastShareWarnAt)
			}
			if len(adminCalls) != 0 {
				t.Fatalf("renaming sent notifications: %v", adminCalls)
			}
			rows, err := repos.UserDevice.ListByUser(ctx, userID)
			if err != nil {
				t.Fatal(err)
			}
			if len(rows) != 1 || rows[0].DeviceID != "dev-1" || rows[0].DeviceName != "Phone-D" || rows[0].Kicked {
				t.Fatalf("renaming must refresh the same device without kicking it: %+v", rows)
			}
		})
	}
}

func TestLoginDeviceLimitStillAppliesAfterRename(t *testing.T) {
	t.Parallel()

	svc, repos, userID := newDeviceServiceForTest(t)
	ctx := t.Context()
	// Record two terminals before enabling the device limit.
	svc.RecordLogin(ctx, userID, "dev-1", "Phone", "Infuse", "1.2.3.4")
	svc.RecordLogin(ctx, userID, "dev-2", "TV", "Emby", "1.2.3.5")
	for _, kv := range [][2]string{
		{SettingAntiShareEnabled, "true"},
		{SettingMaxLoggedClients, "1"},
	} {
		if err := repos.Setting.Set(ctx, kv[0], kv[1]); err != nil {
			t.Fatal(err)
		}
	}
	if err := svc.RecordLogin(ctx, userID, "dev-1", "Renamed Phone", "Infuse", "1.2.3.4"); err != nil {
		t.Fatal(err)
	}
	u, err := repos.User.FindByID(ctx, userID)
	if err != nil {
		t.Fatal(err)
	}
	if !u.IsActive || svc.RecordLogin(ctx, userID, "new", "New", "Emby", "") == nil {
		t.Fatal("lowering a limit must preserve existing devices and reject new ones")
	}
}

func TestPlaybackReportsNeverDisableAccount(t *testing.T) {
	t.Parallel()

	for _, enabled := range []bool{false, true} {
		t.Run(fmt.Sprintf("enabled_%v", enabled), func(t *testing.T) {
			svc, repos, userID := newDeviceServiceForTest(t)
			ctx := t.Context()
			if err := repos.Setting.Set(ctx, SettingAntiShareEnabled, strconv.FormatBool(enabled)); err != nil {
				t.Fatal(err)
			}
			svc.RecordPlayback(ctx, userID, "dev-1", "Phone", "Infuse")
			u, err := repos.User.FindByID(ctx, userID)
			if err != nil || !u.IsActive {
				t.Fatalf("one playback must remain allowed: user=%+v err=%v", u, err)
			}
			svc.RecordPlayback(ctx, userID, "dev-2", "TV", "Emby")
			u, err = repos.User.FindByID(ctx, userID)
			if err != nil {
				t.Fatal(err)
			}
			if !u.IsActive {
				t.Fatalf("progress reports disabled account with anti-share enabled=%v", enabled)
			}
		})
	}
}

func TestDeviceLimitNotifiesAdmin(t *testing.T) {
	t.Parallel()

	svc, repos, userID := newDeviceServiceForTest(t)

	// 启用防共享策略，设置最大并发客户端为 1
	for _, kv := range [][2]string{
		{SettingAntiShareEnabled, "true"},
		{SettingMaxLoggedClients, "1"},
		{SettingClientActiveDays, "30"},
	} {
		if err := repos.Setting.Set(context.Background(), kv[0], kv[1]); err != nil {
			t.Fatal(err)
		}
	}

	var adminCalls []string
	svc.SetAdminNotifier(func(_ context.Context, text string) {
		adminCalls = append(adminCalls, text)
	})

	ctx := t.Context()
	if err := svc.RecordLogin(ctx, userID, "dev-1", "Phone", "Infuse", "1.2.3.4"); err != nil {
		t.Fatal(err)
	}
	err := svc.RecordLogin(ctx, userID, "dev-2", "<TV>", "Emby", "1.2.3.5")
	var limit *DeviceLimitError
	if !errors.As(err, &limit) || limit.Count != 1 || limit.Limit != 1 {
		t.Fatalf("expected 1/1, got %v", err)
	}
	if len(adminCalls) != 1 || !strings.Contains(adminCalls[0], "拒绝新设备 &lt;TV&gt;") {
		t.Fatalf("notification = %v", adminCalls)
	}
	rows, err := repos.UserDevice.ListByUser(ctx, userID)
	if err != nil || len(rows) != 1 || rows[0].Kicked || rows[0].DeviceID != "dev-1" {
		t.Fatalf("existing devices changed: %+v %v", rows, err)
	}
	u, err := repos.User.FindByID(ctx, userID)
	if err != nil || !u.IsActive || u.LastShareWarnAt != nil {
		t.Fatalf("account changed: %+v %v", u, err)
	}
}

func TestDeviceConcurrentAdmissionAndExpiry(t *testing.T) {
	svc, repos, uid := newDeviceServiceForTest(t)
	ctx := t.Context()
	for key, value := range map[string]string{SettingAntiShareEnabled: "true", SettingMaxLoggedClients: "1", SettingClientActiveDays: "1"} {
		if err := repos.Setting.Set(ctx, key, value); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now()
	svc.sessions.now = func() time.Time { return now }
	results := make(chan error, 8)
	for i := range 8 {
		go func() {
			name := fmt.Sprintf("device-%d", i)
			results <- svc.RecordLogin(ctx, uid, name, "TV", "Emby", "")
		}()
	}
	accepted := 0
	for range 8 {
		err := <-results
		var limit *DeviceLimitError
		if err == nil {
			accepted++
		} else if !errors.As(err, &limit) {
			t.Fatal(err)
		}
	}
	if accepted != 1 {
		t.Fatalf("admitted %d devices for one slot", accepted)
	}
	rows, err := repos.UserDevice.ListByUser(ctx, uid)
	if err != nil || len(rows) != 1 {
		t.Fatalf("rows=%v err=%v", rows, err)
	}
	now = now.Add(25 * time.Hour)
	if err := svc.RecordLogin(ctx, uid, "other", "Tablet", "Emby", ""); err != nil {
		t.Fatal(err)
	}
	if _, valid, err := repos.UserDevice.ResolveSession(ctx, uid, rows[0].ID, ""); err != nil || valid {
		t.Fatalf("expired login valid=%t err=%v", valid, err)
	}
}

func TestKickOtherDevicesKeepsCurrentBrowser(t *testing.T) {
	svc, repos, uid := newDeviceServiceForTest(t)
	ctx := t.Context()
	browser := func(id string) string {
		session, err := svc.Admission(model.UserDevice{DeviceID: "browser:" + id, Client: BrowserClientName, Browser: true})(ctx, uid, "")
		if err != nil {
			t.Fatal(err)
		}
		return session
	}
	current := browser("current")
	browser("other")
	if err := svc.RecordLogin(ctx, uid, "tv", "TV", "Emby", ""); err != nil {
		t.Fatal(err)
	}
	if err := svc.KickOtherDevices(ctx, uid, current); err != nil {
		t.Fatal(err)
	}
	rows, err := repos.UserDevice.ListByUser(ctx, uid)
	if err != nil || len(rows) != 3 {
		t.Fatalf("devices=%v err=%v", rows, err)
	}
	for _, d := range rows {
		if d.Kicked == (d.ID == current) {
			t.Fatalf("unexpected state for %s, kicked=%t", d.DeviceID, d.Kicked)
		}
	}
}
