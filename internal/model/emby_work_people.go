package model

import "time"

// EmbyWorkPeople stores the cast once per TMDB work (or local item for NFO).
// Media rows determine ownership and visibility, including after a rematch.
type EmbyWorkPeople struct {
	SourceKey string           `gorm:"primaryKey;size:160"`
	People    []map[string]any `gorm:"serializer:json;type:jsonb;not null"`
	RefreshAt time.Time        `gorm:"not null;index"`
}

func (EmbyWorkPeople) TableName() string { return "emby_work_people" }
