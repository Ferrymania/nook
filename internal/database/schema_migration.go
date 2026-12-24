package database

import (
	"fmt"

	"go.uber.org/zap"
	"gorm.io/gorm"

	"github.com/Ferrymania/nook/internal/config"
	"github.com/Ferrymania/nook/internal/model"
)

// AutoMigrate creates tables for every model registered in the model package.
func AutoMigrate(db *gorm.DB) error {
	return AutoMigrateWithConfig(db, nil, nil)
}

// AutoMigrateWithConfig 与 AutoMigrate 相同，另外接受配置与日志：
// 配置用来决定可选的 PostgreSQL 搜索索引，日志用来记录耗时步骤
// （首次在已有大库上重建索引可能需要数十秒）。两者都可以为 nil。
func AutoMigrateWithConfig(db *gorm.DB, cfg *config.Config, log *zap.Logger) error {
	transcodingOptIn := cfg != nil && cfg.Transcoder.EnabledExplicit && cfg.Transcoder.Enabled
	if !transcodingOptIn && !db.Migrator().HasTable(&model.Setting{}) && !db.Migrator().HasTable(&model.User{}) {
		// Create the settings table and defaults together so a failed first start can retry safely.
		if err := db.Transaction(func(tx *gorm.DB) error {
			if err := tx.AutoMigrate(&model.Setting{}); err != nil {
				return err
			}
			return tx.Create(&[]model.Setting{
				{Key: "playback.direct_only", Value: "true"},
				{Key: "transcode.enabled", Value: "false"},
			}).Error
		}); err != nil {
			return fmt.Errorf("initialize playback defaults: %w", err)
		}
	}
	if err := db.AutoMigrate(model.AllModels()...); err != nil {
		return err
	}
	if err := ensurePerformanceIndexes(db); err != nil {
		return err
	}
	return ensurePostgresSearchIndexes(db, cfg, log)
}

// ensurePostgresSearchIndexes adds optional pg_trgm indexes for case-insensitive media search.
// Missing extension privileges only disable acceleration, not startup or search.
func ensurePostgresSearchIndexes(db *gorm.DB, cfg *config.Config, log *zap.Logger) error {
	if !isPostgres(db) {
		return nil
	}
	if cfg != nil && !cfg.Database.PostgresTrgmIndex {
		if log != nil {
			log.Info("postgres trigram search index disabled; media search falls back to sequential scan")
		}
		return nil
	}
	if err := db.Exec(`CREATE EXTENSION IF NOT EXISTS pg_trgm`).Error; err != nil {
		if log != nil {
			log.Warn("create pg_trgm extension failed; media search falls back to sequential scan", zap.Error(err))
		}
		return nil
	}
	// 首次在已有大库上执行会重建索引（服务尚未开始接受请求），之后每次启动都因
	// IF NOT EXISTS 直接跳过。
	if log != nil {
		log.Info("ensuring postgres trigram search indexes")
	}
	for _, stmt := range []string{
		`CREATE INDEX IF NOT EXISTS idx_media_title_trgm ON media USING gin (title gin_trgm_ops)`,
		`CREATE INDEX IF NOT EXISTS idx_media_original_name_trgm ON media USING gin (original_name gin_trgm_ops)`,
		`CREATE INDEX IF NOT EXISTS idx_media_path_trgm ON media USING gin (path gin_trgm_ops)`,
		`CREATE INDEX IF NOT EXISTS idx_media_genres_trgm ON media USING gin (genres gin_trgm_ops)`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			if log != nil {
				log.Warn("create trigram index failed; media search may fall back to sequential scan",
					zap.String("statement", stmt), zap.Error(err))
			}
			return nil
		}
	}
	return nil
}

func ensurePerformanceIndexes(db *gorm.DB) error {
	statements := []string{
		// 哈希索引约束路径唯一性，普通索引用于按路径查找媒体。
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_media_path_hash ON media(md5(path))`,
		`CREATE INDEX IF NOT EXISTS idx_media_path ON media(path)`,
		`CREATE INDEX IF NOT EXISTS idx_segment_tasks_active_time ON media_segment_tasks (created_at DESC, id DESC) WHERE deleted_at IS NULL`,
		// 完整多级排序索引：媒体库按上映时间分页的 ORDER BY
		// (release_date, year, updated_at, created_at, id) DESC 与索引列完全一致，
		// LIMIT 分页沿索引顺序直取，免去对整库行做临时 B-tree 排序。
		`CREATE INDEX IF NOT EXISTS idx_media_library_recent_active ON media(library_id, release_date DESC, year DESC, updated_at DESC, created_at DESC, id DESC) WHERE deleted_at IS NULL`,
		// 首页与媒体库的最近添加预览复用入库时间索引。
		`CREATE INDEX IF NOT EXISTS idx_media_library_created_active ON media(library_id, created_at DESC) WHERE deleted_at IS NULL`,
		// Telegram incremental notifications seek by the global ingest cursor.
		`CREATE INDEX IF NOT EXISTS idx_media_ingest_created_active ON media(created_at, id) WHERE deleted_at IS NULL`,
		`CREATE INDEX IF NOT EXISTS idx_media_library_episode_active ON media(library_id, season_num, episode_num, created_at DESC) WHERE deleted_at IS NULL`,
		`CREATE INDEX IF NOT EXISTS idx_media_library_root_active ON media(library_id, library_root_id) WHERE deleted_at IS NULL`,
		`CREATE INDEX IF NOT EXISTS idx_media_series_active ON media(series_id, season_num, episode_num) WHERE deleted_at IS NULL`,
		`CREATE INDEX IF NOT EXISTS idx_media_library_series_active ON media(library_id, series_id, season_num, episode_num) WHERE deleted_at IS NULL`,
		`CREATE INDEX IF NOT EXISTS idx_media_library_tmdb_active ON media(library_id, tm_db_id) WHERE deleted_at IS NULL`,
		`CREATE INDEX IF NOT EXISTS idx_media_library_bangumi_active ON media(library_id, bangumi_id) WHERE deleted_at IS NULL`,
		`CREATE INDEX IF NOT EXISTS idx_media_library_douban_active ON media(library_id, douban_id) WHERE deleted_at IS NULL`,
		`CREATE INDEX IF NOT EXISTS idx_media_library_thetvdb_active ON media(library_id, thetvdb_id) WHERE deleted_at IS NULL`,
		`CREATE INDEX IF NOT EXISTS idx_favorites_user_media_active ON favorites(user_id, media_id) WHERE deleted_at IS NULL`,
		`CREATE INDEX IF NOT EXISTS idx_playback_histories_user_media_active ON playback_histories(user_id, media_id, watched_at DESC) WHERE deleted_at IS NULL`,
		`CREATE INDEX IF NOT EXISTS idx_playback_histories_resume_active ON playback_histories(user_id, completed, watched_at DESC) WHERE deleted_at IS NULL`,
		`CREATE INDEX IF NOT EXISTS idx_media_title_active ON media(title) WHERE deleted_at IS NULL`,
		`CREATE INDEX IF NOT EXISTS idx_media_original_name_active ON media(original_name) WHERE deleted_at IS NULL`,
	}

	for _, stmt := range statements {
		if err := db.Exec(stmt).Error; err != nil {
			return err
		}
	}
	return nil
}
