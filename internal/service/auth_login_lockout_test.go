package service

import (
	"errors"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/Ferrymania/nook/internal/model"
)

func TestPasswordLoginLockoutThresholds(t *testing.T) {
	for _, tc := range []struct {
		role  string
		limit int
	}{
		{role: "admin", limit: 5},
		{role: "user", limit: 10},
	} {
		t.Run(tc.role, func(t *testing.T) {
			t.Parallel()
			ctx := t.Context()
			repos, auth, _, _ := newAuthTestServices(t)
			const password = "fixture-password"
			hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
			if err != nil {
				t.Fatal(err)
			}
			user := &model.User{Username: "viewer", Role: tc.role, PasswordHash: string(hash)}
			if err := repos.User.Create(ctx, user); err != nil {
				t.Fatal(err)
			}
			deny := func(attempt string) {
				t.Helper()
				if _, err := auth.authenticatePassword(ctx, user.Username, attempt); !errors.Is(err, ErrInvalidCredentials) {
					t.Fatalf("expected generic credential error, got %v", err)
				}
			}
			getUser := func() *model.User {
				t.Helper()
				state, err := repos.User.FindByID(ctx, user.ID)
				if err != nil || state == nil {
					t.Fatalf("load lockout state: %v", err)
				}
				return state
			}
			for i := 0; i < tc.limit-1; i++ {
				deny("incorrect")
			}
			if state := getUser(); state.FailedLoginAttempts != tc.limit-1 || state.LoginLockedUntil != nil {
				t.Fatalf("account unexpectedly locked after %d failed attempts", tc.limit-1)
			}
			if _, err := auth.authenticatePassword(ctx, user.Username, password); err != nil {
				t.Fatalf("correct password before threshold: %v", err)
			}
			if state := getUser(); state.FailedLoginAttempts != 0 || state.LoginLockedUntil != nil {
				t.Fatal("correct password did not clear failed attempts")
			}
			for i := 0; i < tc.limit-1; i++ {
				deny("incorrect")
			}
			earliestUnlock := time.Now().Add(time.Minute)
			deny("incorrect")
			latestUnlock := time.Now().Add(time.Minute)
			state := getUser()
			if state.FailedLoginAttempts != tc.limit || state.LoginLockedUntil == nil ||
				state.LoginLockedUntil.Before(earliestUnlock.Truncate(time.Microsecond)) ||
				state.LoginLockedUntil.After(latestUnlock) {
				t.Fatalf("wrong lock at threshold: attempts=%d until=%v", state.FailedLoginAttempts, state.LoginLockedUntil)
			}
			deny(password)
			deny("incorrect")
			if retryState := getUser(); retryState.LoginLockedUntil == nil ||
				!retryState.LoginLockedUntil.Equal(*state.LoginLockedUntil) ||
				retryState.FailedLoginAttempts != tc.limit {
				t.Fatal("request during lockout changed its duration or count")
			}
			if err := repos.User.UpdateFields(ctx, user.ID, map[string]any{"login_locked_until": time.Now().Add(-time.Second)}); err != nil {
				t.Fatal(err)
			}
			deny("incorrect")
			if state := getUser(); state.FailedLoginAttempts != 1 || state.LoginLockedUntil != nil {
				t.Fatal("the first failure after expiry should begin a new count")
			}
			if _, err := auth.authenticatePassword(ctx, user.Username, password); err != nil {
				t.Fatalf("correct password after automatic unlock: %v", err)
			}
		})
	}
}

func TestConcurrentPasswordFailuresCountOnceEach(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	repos, auth, _, _ := newAuthTestServices(t)
	sqlDB, err := repos.DB.DB()
	if err != nil {
		t.Fatal(err)
	}
	sqlDB.SetMaxOpenConns(4)
	hash, err := bcrypt.GenerateFromPassword([]byte("fixture-password"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	user := &model.User{Username: "viewer", Role: "user", PasswordHash: string(hash)}
	if err := repos.User.Create(ctx, user); err != nil {
		t.Fatal(err)
	}
	const attempts = 12
	start := make(chan struct{})
	results := make(chan error, attempts)
	for i := 0; i < attempts; i++ {
		go func() {
			<-start
			_, err := auth.authenticatePassword(ctx, user.Username, "incorrect")
			results <- err
		}()
	}
	close(start)
	for i := 0; i < attempts; i++ {
		if err := <-results; !errors.Is(err, ErrInvalidCredentials) {
			t.Errorf("expected a credential error, got %v", err)
		}
	}
	state, err := repos.User.FindByID(ctx, user.ID)
	if err != nil || state == nil {
		t.Fatalf("load lockout state: %v", err)
	}
	if state.FailedLoginAttempts != 10 || state.LoginLockedUntil == nil {
		t.Fatalf("expected lock after 10 failures, got %d failures and lock %v", state.FailedLoginAttempts, state.LoginLockedUntil)
	}
}
