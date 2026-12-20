// Package service — authentication token issuance helpers.
package service

import (
	"context"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/Ferrymania/nook/internal/model"
)

// IssueToken signs a JWT for the given user (60min validity, includes tier).
func (s *AuthService) IssueToken(u *model.User) (string, error) {
	if u.ForcePasswordReset {
		return "", ErrPasswordResetRequired
	}
	claims := Claims{
		UserID:         u.ID,
		Role:           u.Role,
		Tier:           u.Tier,
		SessionVersion: u.SessionVersion,
		RegisteredClaims: jwt.RegisteredClaims{
			IssuedAt:  jwt.NewNumericDate(time.Now()),
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(60 * time.Minute)),
			Issuer:    "nook",
			Subject:   u.ID,
		},
	}
	t := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	return t.SignedString([]byte(s.cfg.Secrets.JWTSecret))
}

const PasswordResetTokenPurpose = "password_reset"

// The initial login grants only access to the password form, with no refresh
// credential. Clearing the database flag cannot turn this into a normal token.
func (s *AuthService) issuePasswordResetToken(u *model.User) (*TokenPair, error) {
	const ttl = 15 * time.Minute
	claims := Claims{
		UserID: u.ID, Role: u.Role, Tier: u.Tier, Purpose: PasswordResetTokenPurpose,
		SessionVersion: u.SessionVersion,
		RegisteredClaims: jwt.RegisteredClaims{
			IssuedAt:  jwt.NewNumericDate(time.Now()),
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(ttl)),
			Issuer:    "nook", Subject: u.ID,
		},
	}
	token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(s.cfg.Secrets.JWTSecret))
	if err != nil {
		return nil, err
	}
	return &TokenPair{AccessToken: token, ExpiresIn: int64(ttl.Seconds()), TokenType: "Bearer"}, nil
}

// IssueEmbyToken keeps internal playback tokens without a revocable device
// session time-limited.
func (s *AuthService) IssueEmbyToken(u *model.User) (string, error) {
	return s.issueEmbyToken(u, "")
}

func (s *AuthService) issueEmbyToken(u *model.User, deviceSessionID string) (string, error) {
	if u.ForcePasswordReset {
		return "", ErrPasswordResetRequired
	}
	now := time.Now()
	claims := Claims{
		UserID:          u.ID,
		Role:            u.Role,
		Tier:            u.Tier,
		Purpose:         model.EmbyTokenPurpose,
		DeviceSessionID: deviceSessionID,
		SessionVersion:  u.SessionVersion,
		RegisteredClaims: jwt.RegisteredClaims{
			IssuedAt: jwt.NewNumericDate(now),
			Issuer:   "nook",
			Subject:  u.ID,
		},
	}
	// A signed device session is checked on every request. Emby clients
	// keep the same token until logout and have no refresh exchange.
	if deviceSessionID == "" {
		claims.ExpiresAt = jwt.NewNumericDate(now.Add(model.EmbyTokenDuration))
	}
	t := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	return t.SignedString([]byte(s.cfg.Secrets.JWTSecret))
}

// RefreshTokens 使用刷新令牌获取新的令牌对。
func (s *AuthService) RefreshTokens(ctx context.Context, refreshToken string) (*TokenPair, error) {
	return s.tokenSvc.Refresh(ctx, refreshToken)
}

// RefreshBrowserTokens binds a pre-upgrade web session on its first rotation.
func (s *AuthService) RefreshBrowserTokens(ctx context.Context, token, browserID string) (*TokenPair, error) {
	return s.tokenSvc.refresh(ctx, token, browserID)
}

// Logout 撤销用户的所有刷新令牌。
func (s *AuthService) Logout(ctx context.Context, userID string) error {
	return s.tokenSvc.RevokeAll(ctx, userID)
}
