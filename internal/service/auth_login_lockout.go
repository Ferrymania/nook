package service

import (
	"context"
	"errors"
	"time"

	"go.uber.org/zap"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/Ferrymania/nook/internal/model"
)

const (
	adminLoginFailureLimit = 5
	userLoginFailureLimit  = 10
	accountLoginLockTime   = time.Minute
)

func passwordLoginError(u *model.User, now time.Time) error {
	switch {
	case !u.IsActive:
		return ErrUserInactive
	case u.ExpiredAt != nil && now.After(*u.ExpiredAt):
		return ErrUserExpired
	case u.LoginLockedUntil != nil && now.Before(*u.LoginLockedUntil):
		return ErrInvalidCredentials
	default:
		return nil
	}
}

// recordPasswordAttempt serializes updates for this account after bcrypt has
// finished. A password change invalidates attempts against the previous hash.
func (s *AuthService) recordPasswordAttempt(ctx context.Context, verifiedUser *model.User, passwordMatches bool) (*model.User, error) {
	// A successful read with no lockout state needs no update. Keep its
	// result even if an unrelated write holds the user's row lock.
	if passwordMatches && verifiedUser.FailedLoginAttempts == 0 && verifiedUser.LoginLockedUntil == nil {
		return verifiedUser, nil
	}
	if !passwordMatches {
		// Record rejected passwords even if the caller disconnects.
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer cancel()
	}

	var current model.User
	err := s.repo.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		err := tx.Clauses(clause.Locking{Strength: "NO KEY UPDATE"}).
			Take(&current, "id = ?", verifiedUser.ID).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrInvalidCredentials
		}
		if err != nil {
			return err
		}
		if current.PasswordHash != verifiedUser.PasswordHash {
			return ErrInvalidCredentials
		}
		now := time.Now()
		if err := passwordLoginError(&current, now); err != nil {
			return err
		}
		if passwordMatches && current.FailedLoginAttempts == 0 && current.LoginLockedUntil == nil {
			return nil
		}
		updateLoginLockout(&current, passwordMatches, now)
		return tx.Model(&current).UpdateColumns(map[string]any{
			"failed_login_attempts": current.FailedLoginAttempts,
			"login_locked_until":    current.LoginLockedUntil,
		}).Error
	})
	if err != nil {
		return nil, err
	}
	if !passwordMatches {
		if current.LoginLockedUntil != nil && s.log != nil {
			s.log.Warn("password login temporarily locked",
				zap.String("user_id", current.ID),
				zap.Int("failed_attempts", current.FailedLoginAttempts),
				zap.Time("locked_until", *current.LoginLockedUntil))
		}
		return nil, ErrInvalidCredentials
	}
	return &current, nil
}

func updateLoginLockout(u *model.User, passwordMatches bool, now time.Time) {
	if passwordMatches || u.LoginLockedUntil != nil {
		u.FailedLoginAttempts = 0
		u.LoginLockedUntil = nil
	}
	if passwordMatches {
		return
	}
	u.FailedLoginAttempts++
	limit := userLoginFailureLimit
	if u.Role == "admin" {
		limit = adminLoginFailureLimit
	}
	if u.FailedLoginAttempts >= limit {
		until := now.Add(accountLoginLockTime)
		u.LoginLockedUntil = &until
	}
}
