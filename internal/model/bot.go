package model

import (
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// UserDevice 按账号和设备 ID 记录登录。浏览器使用独立 Cookie，未提供 ID 的播放器使用设备指纹。
type UserDevice struct {
	Base
	UserID      string     `gorm:"index;size:36;not null;uniqueIndex:uniq_user_device" json:"user_id"`
	DeviceID    string     `gorm:"size:128;not null;uniqueIndex:uniq_user_device" json:"device_id"`
	DeviceName  string     `gorm:"size:128" json:"device_name,omitempty"`
	Client      string     `gorm:"size:128" json:"client,omitempty"`
	Fingerprint string     `gorm:"size:64" json:"fingerprint,omitempty"`
	LastIP      string     `gorm:"size:64" json:"last_ip,omitempty"`
	FirstSeenAt time.Time  `json:"first_seen_at"`
	LastSeenAt  time.Time  `gorm:"index" json:"last_seen_at"`
	LastPlayAt  *time.Time `gorm:"index" json:"last_play_at,omitempty"`
	Warnings    int        `gorm:"default:0" json:"warnings"`   // 指纹不匹配累计告警次数
	Kicked      bool       `gorm:"default:false" json:"kicked"` // 被一键踢下线（强制重新登录）
	Browser     bool       `gorm:"not null;default:false" json:"browser,omitempty"`
	Realtime    bool       `gorm:"-" json:"realtime,omitempty"`
	Online      bool       `gorm:"-" json:"online,omitempty"`
	Playing     bool       `gorm:"-" json:"playing,omitempty"`
}

// BeforeCreate 生成 UUID。
func (d *UserDevice) BeforeCreate(_ *gorm.DB) error {
	if d.ID == "" {
		d.ID = uuid.NewString()
	}
	return nil
}
