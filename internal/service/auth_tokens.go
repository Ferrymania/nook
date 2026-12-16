// Package service — authentication token issuance helpers.
package service

import (
	"context"
	"errors"
	"strings"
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

const (
	ExternalPlaybackTokenPurpose         = "external_play"
	ExternalPlaybackTokenMinDuration     = 15 * time.Minute
	ExternalPlaybackTokenGraceDuration   = 30 * time.Minute
	ExternalPlaybackTokenUnknownDuration = 6 * time.Hour
	ExternalPlaybackTokenMaxDuration     = 24 * time.Hour
)

func ExternalPlaybackTokenDurationForMedia(durationSec int) time.Duration {
	if durationSec <= 0 {
		return ExternalPlaybackTokenUnknownDuration
	}
	duration := time.Duration(durationSec)*time.Second + ExternalPlaybackTokenGraceDuration
	if duration < ExternalPlaybackTokenMinDuration {
		return ExternalPlaybackTokenMinDuration
	}
	if duration > ExternalPlaybackTokenMaxDuration {
		return ExternalPlaybackTokenMaxDuration
	}
	return duration
}

// IssueExternalPlaybackToken signs a short-lived, media-scoped JWT for URLs
// that are handed to third-party players. It must not be accepted as a
// reusable account/session token for arbitrary media playback.
func (s *AuthService) IssueExternalPlaybackToken(u *model.User, mediaID string, durationSec int) (string, error) {
	if u.ForcePasswordReset {
		return "", ErrPasswordResetRequired
	}
	mediaID = strings.TrimSpace(mediaID)
	if mediaID == "" {
		return "", errors.New("media id required")
	}
	claims := Claims{
		UserID:         u.ID,
		Role:           u.Role,
		Tier:           u.Tier,
		Purpose:        ExternalPlaybackTokenPurpose,
		MediaID:        mediaID,
		SessionVersion: u.SessionVersion,
		RegisteredClaims: jwt.RegisteredClaims{
			IssuedAt:  jwt.NewNumericDate(time.Now()),
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(ExternalPlaybackTokenDurationForMedia(durationSec))),
			Issuer:    "nook",
			Subject:   u.ID,
		},
	}
	t := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	return t.SignedString([]byte(s.cfg.Secrets.JWTSecret))
}

// EmbyTokenDuration 是第三方 Emby/Jellyfin 客户端访问令牌的有效期。
// Emby 协议没有 refresh token 机制——客户端登录一次后把 AccessToken
// 长期保存并反复使用，直到用户主动登出。若给它们签发 60 分钟的普通
// access token，客户端每小时就会掉登录、无法播放、媒体库无法刷新。
// 因此为这些设备签发长期令牌（与 refresh token 一致的 30 天），匹配
// Emby 持久化令牌的语义。
const EmbyTokenDuration = model.EmbyTokenDuration

// IssueEmbyToken signs a persistent access token for the Emby/Jellyfin-compatible API.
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
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(EmbyTokenDuration)),
			Issuer:    "nook",
			Subject:   u.ID,
		},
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
