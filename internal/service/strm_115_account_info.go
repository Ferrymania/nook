package service

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/Ferrymania/nook/internal/model"
	"github.com/Ferrymania/nook/internal/service/cloud"
)

// Strm115AccountInfo contains the account details displayed in STRM management.
type Strm115AccountInfo struct {
	RemainingSpace string `json:"remaining_space,omitempty"`
	RemainingBytes *int64 `json:"remaining_bytes,omitempty"`
	VIPExpiresAt   *int64 `json:"vip_expires_at,omitempty"`
}

func (s *StrmService) Account115Info(ctx context.Context, account *model.StrmAccount) (*Strm115AccountInfo, error) {
	provider, err := s.providerFor(ctx, account)
	if err != nil {
		return nil, err
	}
	openProvider, ok := provider.(cloud.OpenAPI115Provider)
	if !ok || openProvider.OpenClient().CurrentAccessToken() == "" {
		return nil, errors.New("请先授权 115 网盘账号")
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	info, err := openProvider.OpenClient().FetchUserInfo(ctx)
	if err != nil {
		return nil, err
	}
	return &Strm115AccountInfo{
		RemainingSpace: strings.TrimSpace(info.SpaceInfo.Remaining.SizeFormat),
		RemainingBytes: parse115AccountNumber(info.SpaceInfo.Remaining.Size.String()),
		VIPExpiresAt:   parse115AccountNumber(info.VIPInfo.Expire.String()),
	}, nil
}

func parse115AccountNumber(raw string) *int64 {
	value, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
	if err != nil || value < 0 {
		return nil
	}
	return &value
}
