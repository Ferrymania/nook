package model

import "time"

// MovieCollection is an administrator-curated group in the media catalogue.
type MovieCollection struct {
	Base
	Name string `gorm:"size:128;not null"`
}

// The key identifies the movie rather than an individual playable version.
type MovieCollectionMember struct {
	CollectionID string `gorm:"primaryKey;size:36"`
	MovieKey     string `gorm:"primaryKey;size:160"`
	MediaID      string `gorm:"size:36;not null"`
}

// TMDbMovieCollection records the provider's collection for a matched film.
// A zero CollectionID records a successful lookup with no collection.
type TMDbMovieCollection struct {
	MovieID      int       `gorm:"primaryKey;autoIncrement:false"`
	CollectionID int       `gorm:"not null;index"`
	Name         string    `gorm:"size:512"`
	PosterURL    string    `gorm:"size:1024"`
	BackdropURL  string    `gorm:"size:1024"`
	CheckedAt    time.Time `gorm:"not null"`
	RefreshAt    time.Time `gorm:"not null"`
}

func (TMDbMovieCollection) TableName() string { return "tm_db_movie_collections" }
