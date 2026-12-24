package service

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"go.uber.org/zap"
	"golang.org/x/crypto/bcrypt"

	"github.com/Ferrymania/nook/internal/config"
	"github.com/Ferrymania/nook/internal/database"
	"github.com/Ferrymania/nook/internal/model"
	"github.com/Ferrymania/nook/internal/repository"
	"github.com/Ferrymania/nook/internal/testutil"
	"gorm.io/gorm"
)

func newAuthTestServices(t *testing.T) (*repository.Container, *AuthService, *ProfileService, *PermissionService) {
	t.Helper()
	db := newServiceTestDB(t, &model.User{}, &model.UserPermission{}, &model.RefreshToken{}, &model.Setting{})
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	sqlDB.SetMaxOpenConns(1)
	repos := repository.New(db)
	cfg := &config.Config{}
	cfg.Secrets.JWTSecret = "test-secret"
	log := zap.NewNop()
	permissions := NewPermissionService(log, repos)
	tokenSvc := NewTokenService(cfg, log, repos)
	auth := NewAuthService(cfg, log, repos, tokenSvc, permissions)
	profile := NewProfileService(log, repos)
	return repos, auth, profile, permissions
}

func TestRegisterRejectsMoreThanTwentyUsers(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	repos, auth, _, _ := newAuthTestServices(t)
	for i := 0; i < MaxUsers; i++ {
		if err := repos.User.Create(ctx, &model.User{
			Username:     fmt.Sprintf("user-%02d", i),
			PasswordHash: "hash",
			Role:         "user",
			Tier:         "free",
		}); err != nil {
			t.Fatal(err)
		}
	}

	_, _, err := auth.Register(ctx, "overflow", "password")
	if !errors.Is(err, ErrUserLimitReached) {
		t.Fatalf("expected ErrUserLimitReached, got %v", err)
	}
}

func TestDeletedUserCanBeRecreatedWithSameUsername(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	repos, auth, _, _ := newAuthTestServices(t)
	user, _, err := auth.Register(ctx, "viewer", "old-password")
	if err != nil {
		t.Fatalf("register old user: %v", err)
	}
	if err := repos.User.Delete(ctx, user.ID); err != nil {
		t.Fatalf("delete user: %v", err)
	}

	next, _, err := auth.Register(ctx, "viewer", "new-password")
	if err != nil {
		t.Fatalf("register same username after delete: %v", err)
	}
	if next.ID == user.ID {
		t.Fatal("recreated user should be a new account row")
	}
	if _, err := auth.Login(ctx, "viewer", "new-password"); err != nil {
		t.Fatalf("login recreated user: %v", err)
	}
}

func TestRegisterReleasesLegacySoftDeletedUsername(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	repos, auth, _, _ := newAuthTestServices(t)
	if err := repos.User.Create(ctx, &model.User{
		Username:     "legacy",
		PasswordHash: "hash",
		Role:         "user",
		Tier:         "free",
	}); err != nil {
		t.Fatal(err)
	}
	legacy, err := repos.User.FindByUsername(ctx, "legacy")
	if err != nil || legacy == nil {
		t.Fatalf("find legacy user: %v", err)
	}
	if err := repos.DB.Delete(&model.User{}, "id = ?", legacy.ID).Error; err != nil {
		t.Fatalf("legacy soft delete: %v", err)
	}

	if _, _, err := auth.Register(ctx, "legacy", "new-password"); err != nil {
		t.Fatalf("register should release old soft-deleted username: %v", err)
	}
}

func TestAdminResetPasswordAllowsLoginWithNewPassword(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	_, auth, _, _ := newAuthTestServices(t)
	user, _, err := auth.Register(ctx, "viewer", "old-password")
	if err != nil {
		t.Fatalf("register: %v", err)
	}

	if err := auth.ResetPassword(ctx, user.ID, "new-password"); err != nil {
		t.Fatalf("reset password: %v", err)
	}
	if _, err := auth.Login(ctx, "viewer", "old-password"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("old password should fail, got %v", err)
	}
	if _, err := auth.Login(ctx, "viewer", "new-password"); err != nil {
		t.Fatalf("new password should login: %v", err)
	}
}

func TestLoginAcceptsUsernameCaseVariant(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	_, auth, _, _ := newAuthTestServices(t)
	if _, _, err := auth.Register(ctx, "viewer", "password"); err != nil {
		t.Fatalf("register: %v", err)
	}
	if _, err := auth.Login(ctx, "Viewer", "password"); err != nil {
		t.Fatalf("case variant username should login: %v", err)
	}
}

func TestLoginKeepsOnlyConfiguredActiveRefreshTokens(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	repos, auth, _, _ := newAuthTestServices(t)
	user, _, err := auth.Register(ctx, "viewer", "password")
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	if err := repos.Setting.Set(ctx, SettingMaxLoggedClients, "3"); err != nil {
		t.Fatalf("set max clients: %v", err)
	}

	for i := 0; i < 5; i++ {
		if _, err := auth.Login(ctx, "viewer", "password"); err != nil {
			t.Fatalf("login %d: %v", i+1, err)
		}
	}

	var active int64
	if err := repos.DB.Model(&model.RefreshToken{}).
		Where("user_id = ? AND revoked = ? AND expires_at > ?", user.ID, false, time.Now()).
		Count(&active).Error; err != nil {
		t.Fatalf("count active refresh tokens: %v", err)
	}
	if active != 3 {
		t.Fatalf("active refresh tokens should be capped at 3, got %d", active)
	}
}

func TestLoginRetriesTransientRowLock(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	cfg := &config.Config{}
	cfg.App.DataDir = t.TempDir()
	cfg.Database.MaxOpenConns = 4
	cfg.Database.MaxIdleConns = 2
	cfg.Secrets.JWTSecret = "test-secret"
	log := zap.NewNop()
	db, err := testutil.Open(t, &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sqlDB.Close() }()
	if err := database.AutoMigrate(db); err != nil {
		t.Fatal(err)
	}
	repos := repository.New(db)
	permissions := NewPermissionService(log, repos)
	auth := NewAuthService(cfg, log, repos, NewTokenService(cfg, log, repos), permissions)
	hash, err := bcrypt.GenerateFromPassword([]byte("password"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	if err := repos.User.Create(ctx, &model.User{
		Username:     "viewer",
		PasswordHash: string(hash),
		Role:         "user",
		Tier:         "free",
		IsActive:     true,
	}); err != nil {
		t.Fatal(err)
	}

	tx := repos.DB.Begin()
	if err := tx.Exec("UPDATE users SET updated_at = updated_at WHERE username = ?", "viewer").Error; err != nil {
		t.Fatal(err)
	}
	release := make(chan struct{})
	go func() {
		timer := time.NewTimer(250 * time.Millisecond)
		defer timer.Stop()
		select {
		case <-release:
		case <-timer.C:
		}
		_ = tx.Rollback().Error
	}()
	defer close(release)

	if _, err := auth.Login(ctx, "viewer", "password"); err != nil {
		t.Fatalf("login should survive a transient row lock: %v", err)
	}
}

func TestLoginSurvivesOneReservedPostgresConnection(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	cfg := &config.Config{}
	cfg.App.DataDir = t.TempDir()
	cfg.Database.MaxOpenConns = 4
	cfg.Database.MaxIdleConns = 2
	cfg.Secrets.JWTSecret = "test-secret"
	log := zap.NewNop()
	db, err := testutil.Open(t, &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sqlDB.Close() }()
	if err := database.AutoMigrate(db); err != nil {
		t.Fatal(err)
	}
	repos := repository.New(db)
	permissions := NewPermissionService(log, repos)
	auth := NewAuthService(cfg, log, repos, NewTokenService(cfg, log, repos), permissions)
	hash, err := bcrypt.GenerateFromPassword([]byte("password"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	if err := repos.User.Create(ctx, &model.User{
		Username:     "viewer",
		PasswordHash: string(hash),
		Role:         "user",
		Tier:         "free",
		IsActive:     true,
	}); err != nil {
		t.Fatal(err)
	}

	reserved, err := sqlDB.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reserved.Close() }()

	loginCtx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	if _, err := auth.Login(loginCtx, "viewer", "password"); err != nil {
		t.Fatalf("login should not be blocked by one reserved PostgreSQL connection: %v", err)
	}
}

func TestLoginReturnsTokensWhenPostgresRowLockPersists(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	cfg := &config.Config{}
	cfg.App.DataDir = t.TempDir()
	cfg.Database.MaxOpenConns = 4
	cfg.Database.MaxIdleConns = 2
	cfg.Secrets.JWTSecret = "test-secret"
	log := zap.NewNop()
	db, err := testutil.Open(t, &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sqlDB.Close() }()
	if err := database.AutoMigrate(db); err != nil {
		t.Fatal(err)
	}
	repos := repository.New(db)
	permissions := NewPermissionService(log, repos)
	auth := NewAuthService(cfg, log, repos, NewTokenService(cfg, log, repos), permissions)
	hash, err := bcrypt.GenerateFromPassword([]byte("password"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	user := &model.User{
		Username:     "viewer",
		PasswordHash: string(hash),
		Role:         "user",
		Tier:         "free",
		IsActive:     true,
	}
	if err := repos.User.Create(ctx, user); err != nil {
		t.Fatal(err)
	}

	tx := repos.DB.Begin()
	if err := tx.Exec("UPDATE users SET updated_at = updated_at WHERE username = ?", "viewer").Error; err != nil {
		t.Fatal(err)
	}
	resp, err := auth.Login(ctx, "viewer", "password")
	if err != nil {
		t.Fatalf("login should return tokens while refresh token store is delayed: %v", err)
	}
	if resp == nil || resp.Tokens == nil || resp.Tokens.AccessToken == "" || resp.Tokens.RefreshToken == "" {
		t.Fatalf("login returned incomplete token pair: %#v", resp)
	}

	if err := tx.Rollback().Error; err != nil {
		t.Fatal(err)
	}
	wantHash := repository.HashToken(resp.Tokens.RefreshToken)
	deadline := time.Now().Add(5 * time.Second)
	for {
		var count int64
		if err := repos.DB.Model(&model.RefreshToken{}).Where("token_hash = ?", wantHash).Count(&count).Error; err != nil {
			t.Fatal(err)
		}
		if count == 1 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("delayed refresh token store did not complete")
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func TestDefaultPermissionsAreViewerOnly(t *testing.T) {
	t.Parallel()

	perms := DefaultPermissions("user-1")
	if !perms.CanViewDashboard || !perms.CanPlayMedia {
		t.Fatal("viewer defaults must allow library viewing and playback")
	}
	if perms.CanEditMedia || perms.CanRescrape || perms.CanCaptureFrames ||
		perms.CanManageSites || perms.CanManageUsers || perms.CanManageStrm {
		t.Fatal("viewer defaults must not allow scraping, media edits, or file management")
	}
}

func TestAdminEffectivePermissionsAreAllGranted(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	repos, _, _, permissions := newAuthTestServices(t)
	admin := &model.User{Username: "admin", PasswordHash: "hash", Role: "admin", Tier: "plus"}
	if err := repos.User.Create(ctx, admin); err != nil {
		t.Fatal(err)
	}

	perms, err := permissions.Effective(ctx, admin.ID)
	if err != nil {
		t.Fatal(err)
	}
	for key, granted := range perms.PermissionMap() {
		if !granted {
			t.Errorf("admin lacks %s", key)
		}
	}
	if row, err := repos.Permission.FindByUserID(ctx, admin.ID); err != nil || row != nil {
		t.Fatalf("admin lookup should skip permission storage, got %+v, %v", row, err)
	}
}

func TestPermissionInitializationPreservesSavedGrants(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	repos, _, _, svc := newAuthTestServices(t)
	user := &model.User{Username: "viewer", PasswordHash: "hash", Role: "user", Tier: "plus"}
	if err := repos.User.Create(ctx, user); err != nil {
		t.Fatal(err)
	}
	defaults := DefaultPermissions(user.ID)
	saved, err := svc.Effective(ctx, user.ID)
	if err != nil || saved == nil || saved.ID == "" || !maps.Equal(saved.PermissionMap(), defaults.PermissionMap()) {
		t.Fatalf("first lookup = %+v, %v", saved, err)
	}
	saved.CanFavorite, saved.CanRescrape = false, true
	if err := svc.Save(ctx, user.ID, saved); err != nil {
		t.Fatal(err)
	}
	// Simulate a second initializer that saw no row before the user saved changes.
	existing, err := repos.Permission.CreateIfMissing(ctx, DefaultPermissions(user.ID))
	if err != nil || existing == nil || existing.ID != saved.ID || !maps.Equal(existing.PermissionMap(), saved.PermissionMap()) {
		t.Fatalf("conflicting initializer = %+v, %v", existing, err)
	}
	current, err := svc.Effective(ctx, user.ID)
	if err != nil || current == nil || !maps.Equal(current.PermissionMap(), saved.PermissionMap()) {
		t.Fatalf("saved grants = %+v, %v", current, err)
	}
	if _, err := svc.Reset(ctx, user.ID); err != nil {
		t.Fatal(err)
	}
	reset, err := svc.EnsureForUser(ctx, user.ID)
	if err != nil || reset == nil || reset.ID != saved.ID || !maps.Equal(reset.PermissionMap(), defaults.PermissionMap()) {
		t.Fatalf("reset grants = %+v, %v", reset, err)
	}
}

func TestDefaultAdminCannotBeDemoted(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	repos, _, profile, _ := newAuthTestServices(t)
	admin := &model.User{Username: "admin", PasswordHash: "hash", Role: "admin", Tier: "plus"}
	if err := repos.User.Create(ctx, admin); err != nil {
		t.Fatal(err)
	}

	_, err := profile.AdminUpdateRole(ctx, admin.ID, "user")
	if err == nil {
		t.Fatal("expected default admin demotion to be rejected")
	}
}

func TestEmbyTokensWithoutDeviceStillExpire(t *testing.T) {
	t.Parallel()
	auth := &AuthService{cfg: &config.Config{Secrets: config.SecretsConfig{JWTSecret: "test-secret"}}}
	u := &model.User{Base: model.Base{ID: "u-emby"}, Username: "emby", Role: "user", Tier: "plus"}

	tok, err := auth.IssueEmbyToken(u)
	if err != nil {
		t.Fatalf("IssueEmbyToken: %v", err)
	}

	claims := &Claims{}
	parsed, err := jwt.ParseWithClaims(tok, claims, func(*jwt.Token) (interface{}, error) {
		return []byte("test-secret"), nil
	})
	if err != nil || !parsed.Valid {
		t.Fatalf("token did not parse/validate: %v", err)
	}
	if claims.UserID != "u-emby" || claims.Role != "user" || claims.Tier != "plus" {
		t.Fatalf("unexpected claims: %+v", claims)
	}
	if claims.ExpiresAt == nil || claims.IssuedAt == nil || claims.ExpiresAt.Sub(claims.IssuedAt.Time) != model.EmbyTokenDuration {
		t.Fatal("unbound token must retain its fixed expiry")
	}
}
