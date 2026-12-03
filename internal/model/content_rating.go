package model

import (
	"strings"
	"time"
)

// ContentRating preserves the certificate independently of the audience score.
// Level is an application ordering, not an age recommendation. Unknown is 0.
type ContentRating struct {
	OfficialRating         string     `gorm:"size:64;not null;default:''" json:"official_rating,omitempty"`
	RatingCountry          string     `gorm:"size:8;not null;default:''" json:"rating_country,omitempty"`
	ContentRatingLevel     int        `gorm:"not null;default:0" json:"content_rating_level,omitempty"`
	ContentRatingSource    string     `gorm:"size:16;not null;default:''" json:"content_rating_source,omitempty"`
	ContentRatingCheckedAt *time.Time `json:"content_rating_checked_at,omitempty"`
}

// These are Nook's comparison tiers for filtering, not official equivalences
// between national schemes. Keep the raw country and certificate for display.
var contentRatingLevels = map[string]map[string]int{
	"US": {"G": 10, "TV-Y": 10, "TV-G": 10, "TV-Y7": 15, "TV-Y7-FV": 15, "PG": 20, "TV-PG": 20, "PG-13": 30, "TV-14": 35, "R": 40, "NC-17": 50, "TV-MA": 50},
	"IE": {"G": 10, "PG": 20, "12": 30, "12A": 30, "15": 40, "15A": 40, "16": 40, "18": 50},
	"KR": {"ALL": 10, "7": 15, "12": 30, "15": 40, "18": 50, "19": 50},
	"SG": {"G": 10, "PG": 20, "PG13": 30, "NC16": 40, "M18": 50, "R21": 50},
	"BR": {"L": 10, "10": 20, "12": 30, "14": 35, "16": 40, "18": 50},
	"TW": {"0+": 10, "6+": 20, "12+": 30, "15+": 40, "18+": 50, "普遍級": 10, "保護級": 20, "輔12級": 30, "輔15級": 40, "限制級": 50},
	"HK": {"I": 10, "IIA": 30, "IIB": 40, "III": 50},
}

func ContentRatingLevel(raw, country string) int {
	raw, country = NormalizeContentRating(raw, country)
	return contentRatingLevels[country][raw]
}

func NormalizeContentRating(raw, country string) (string, string) {
	raw, country = strings.ToUpper(strings.TrimSpace(raw)), strings.ToUpper(strings.TrimSpace(country))
	if prefix, value, ok := strings.Cut(raw, ":"); ok {
		if country == "" {
			country = strings.TrimSpace(prefix)
		}
		raw = strings.TrimSpace(value)
	}
	if country == "USA" {
		country = "US"
	}
	if country == "" {
		if contentRatingLevels["US"][raw] > 0 {
			country = "US"
		}
	}
	return raw, country
}

func NewContentRating(raw, country, source string) ContentRating {
	raw, country = NormalizeContentRating(raw, country)
	now := time.Now().UTC()
	return ContentRating{OfficialRating: raw, RatingCountry: country, ContentRatingLevel: ContentRatingLevel(raw, country), ContentRatingSource: source, ContentRatingCheckedAt: &now}
}

type ContentRatingPolicy struct {
	MaxContentRatingLevel int
	HideUnrated           bool
}

func (p ContentRatingPolicy) AllowsContentRating(level int) bool {
	if level <= 0 {
		return !p.HideUnrated
	}
	return p.MaxContentRatingLevel <= 0 || level <= p.MaxContentRatingLevel
}

func (p ContentRatingPolicy) Restricted() bool { return p.MaxContentRatingLevel > 0 || p.HideUnrated }
