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
	UsedSpace      string `json:"used_space,omitempty"`
	UsedBytes      *int64 `json:"used_bytes,omitempty"`
	TotalSpace     string `json:"total_space,omitempty"`
	TotalBytes     *int64 `json:"total_bytes,omitempty"`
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
	remainingBytes := parse115AccountNumber(info.SpaceInfo.Remaining.Size.String())
	usedBytes := parse115AccountNumber(info.SpaceInfo.Used.Size.String())
	totalBytes := parse115AccountNumber(info.SpaceInfo.Total.Size.String())
	if usedBytes == nil && totalBytes != nil && remainingBytes != nil && *remainingBytes <= *totalBytes {
		used := *totalBytes - *remainingBytes
		usedBytes = &used
	}
	return &Strm115AccountInfo{
		RemainingSpace: strings.TrimSpace(info.SpaceInfo.Remaining.SizeFormat),
		RemainingBytes: remainingBytes,
		UsedSpace:      strings.TrimSpace(info.SpaceInfo.Used.SizeFormat),
		UsedBytes:      usedBytes,
		TotalSpace:     strings.TrimSpace(info.SpaceInfo.Total.SizeFormat),
		TotalBytes:     totalBytes,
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
