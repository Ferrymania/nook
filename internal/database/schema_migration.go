package database

import (
	"fmt"
	"strings"

	"go.uber.org/zap"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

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
	legacyEpisodeArtwork := db.Migrator().HasTable(&model.Media{}) && !db.Migrator().HasColumn(&model.Media{}, "EpisodeStillURL")
	// 必须先于 AutoMigrate：旧库中可能已有重复的 (user_id, media_id) 历史行，
	// 不去重会导致唯一索引 uniq_user_history 创建失败。
	if err := dedupePlaybackHistories(db); err != nil {
		return err
	}
	if err := db.AutoMigrate(model.AllModels()...); err != nil {
		return err
	}
	// Avoid taking an ALTER TABLE lock on every startup after the upgrade.
	if db.Migrator().HasColumn(&model.UserPermission{}, "can_external_player") {
		if err := db.Exec("ALTER TABLE user_permissions DROP COLUMN IF EXISTS can_external_player").Error; err != nil {
			return fmt.Errorf("remove retired external player permission: %w", err)
		}
	}
	if err := db.Where("key IN ?", []string{"scan.periodic_enabled", "scan.last_periodic_date"}).Delete(&model.Setting{}).Error; err != nil {
		return fmt.Errorf("remove retired periodic scan settings: %w", err)
	}
	if err := seedIndexedCreditSeasons(db); err != nil {
		return err
	}
	if err := backfillRegionalRatingLevels(db); err != nil {
		return err
	}
	if err := backfillSegmentTasks(db); err != nil {
		return err
	}
	if err := backfillLegacyEpisodeStills(db, legacyEpisodeArtwork); err != nil {
		return err
	}
	if err := ensurePostgresColumnCompatibility(db); err != nil {
		return err
	}
	if err := ensurePerformanceIndexes(db); err != nil {
		return err
	}
	if err := ensureMediaPathIndex(db); err != nil {
		return err
	}
	if err := ensureLibraryRootsCompatibility(db); err != nil {
		return err
	}

	return ensurePostgresSearchIndexes(db, cfg, log)
}

// Existing series credits already cover the seasons present at upgrade.
func seedIndexedCreditSeasons(db *gorm.DB) error {
	return db.Transaction(func(tx *gorm.DB) error {
		marker := model.Setting{Key: "media.indexed_credit_seasons_v1", Value: "true"}
		insert := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&marker)
		if insert.Error != nil || insert.RowsAffected == 0 {
			return insert.Error
		}
		return tx.Exec(`UPDATE emby_work_people AS w SET indexed_seasons = s.seasons FROM (
			SELECT tm_db_id, jsonb_agg(DISTINCT season_num) AS seasons FROM media
			WHERE deleted_at IS NULL AND tm_db_id > 0 AND (season_num > 0 OR episode_num > 0)
			GROUP BY tm_db_id
		) s WHERE w.source_key = 'tmdb:' || s.tm_db_id || ':tv' AND w.indexed_seasons IS NULL`).Error
	})
}

// Recompute stored filter levels before requests can read the upgraded library.
func backfillRegionalRatingLevels(db *gorm.DB) error {
	return db.Transaction(func(tx *gorm.DB) error {
		marker := model.Setting{Key: "media.regional_rating_levels_v1", Value: "true"}
		insert := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&marker)
		if insert.Error != nil || insert.RowsAffected == 0 {
			return insert.Error
		}
		for _, table := range []any{&model.Media{}, &model.Series{}} {
			var ratings []model.ContentRating
			if err := tx.Unscoped().Model(table).Distinct("rating_country", "official_rating").
				Where("content_rating_level = 0 AND official_rating <> ''").Scan(&ratings).Error; err != nil {
				return err
			}
			for _, r := range ratings {
				level := model.ContentRatingLevel(r.OfficialRating, r.RatingCountry)
				if level > 0 {
					if err := tx.Unscoped().Model(table).Where("rating_country = ? AND official_rating = ? AND content_rating_level = 0", r.RatingCountry, r.OfficialRating).
						UpdateColumn("content_rating_level", level).Error; err != nil {
						return err
					}
				}
			}
		}
		return nil
	})
}

// On upgrade, retain exactly the images previously exposed as episode Primary.
// Subsequent runs only recover the unambiguous legacy TMDb w500 format.
func backfillLegacyEpisodeStills(db *gorm.DB, legacy bool) error {
	q := db.Model(&model.Media{}).
		Where("season_num > 0 OR episode_num > 0").
		Where("episode_still_url IS NULL OR episode_still_url = ''").
		Where("backdrop_url IS NOT NULL AND backdrop_url <> ''")
	if !legacy {
		q = q.Where("tm_db_id > 0 AND backdrop_url LIKE ?", "%/w500/%")
	}
	return q.UpdateColumn("episode_still_url", gorm.Expr("backdrop_url")).Error
}

// ensureMediaPathIndex 建立 media.path 的唯一约束与等值查找索引。
//
// 模型上不再用 gorm:"uniqueIndex"（见 model.Media.Path 的注释）：PostgreSQL 的
// btree 单条索引项上限是 2704 字节，varchar(1024) 在中文路径下可达 3072 字节，
// 对整列建唯一索引会让这类行插入时报
//
//	index row size ... exceeds btree version 4 maximum 2704
//
// 所以 PostgreSQL 改用 md5(path) 的表达式唯一索引（定长 32 字节，永远塞得下），
// 同时保留一条普通索引 idx_media_path 供 path = ? 等值查找（扫描与 upsert 的
// 热路径）使用。
func ensureMediaPathIndex(db *gorm.DB) error {
	if db == nil || !db.Migrator().HasTable("media") {
		return nil
	}
	// 先建哈希唯一索引：此时旧索引还在，唯一性不会出现空窗。
	if err := db.Exec(`CREATE UNIQUE INDEX IF NOT EXISTS idx_media_path_hash ON media(md5(path))`).Error; err != nil {
		return err
	}
	unique, found, err := postgresIndexIsUnique(db, "idx_media_path")
	if err != nil {
		return err
	}
	if found && unique {
		if err := db.Exec(`DROP INDEX IF EXISTS idx_media_path`).Error; err != nil {
			return err
		}
	}
	return db.Exec(`CREATE INDEX IF NOT EXISTS idx_media_path ON media(path)`).Error
}

// postgresIndexIsUnique 报告当前 schema 下是否存在该索引、以及它是否唯一。
func postgresIndexIsUnique(db *gorm.DB, indexName string) (unique bool, found bool, err error) {
	// 用指针接 bool：没有匹配行时 Scan 不报错，nil 即代表索引不存在。
	var row struct {
		IsUnique *bool
	}
	if err := db.Raw(`
SELECT i.indisunique AS is_unique
FROM pg_class c
JOIN pg_index i ON i.indexrelid = c.oid
JOIN pg_namespace n ON n.oid = c.relnamespace
WHERE n.nspname = current_schema() AND c.relname = ?
`, indexName).Scan(&row).Error; err != nil {
		return false, false, err
	}
	if row.IsUnique == nil {
		return false, false, nil
	}
	return *row.IsUnique, true, nil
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

// dedupePlaybackHistories removes duplicate (user_id, media_id) rows left by
// the former read-then-write upsert, so the uniq_user_history composite unique
// index can be created on existing databases. Keeps the most recent row per
// pair, preferring live rows over soft-deleted ones.
func dedupePlaybackHistories(db *gorm.DB) error {
	if !db.Migrator().HasTable("playback_histories") {
		return nil
	}
	return db.Exec(`
DELETE FROM playback_histories WHERE id IN (
	SELECT id FROM (
		SELECT id, ROW_NUMBER() OVER (
			PARTITION BY user_id, media_id
			ORDER BY deleted_at IS NULL DESC, watched_at DESC, id DESC
		) AS rn
		FROM playback_histories
	) ranked
	WHERE ranked.rn > 1
)`).Error
}

func ensurePostgresColumnCompatibility(db *gorm.DB) error {
	if !isPostgres(db) {
		return nil
	}
	// 只在类型确实不匹配时才 ALTER。
	//
	// PostgreSQL 的 ALTER COLUMN ... TYPE 只要类型声明与目标不同就会整表重写并
	// 重建相关索引，执行期间持有 ACCESS EXCLUSIVE 锁。此前这里每次启动都无条件
	// 发这 7 条语句：类型其实早已一致，但几十万行的 media 表仍然被反复重写，
	// 启动会卡住数分钟，且期间这张表连读都被阻塞。
	changes := []struct {
		table  string
		column string
		target string
	}{
		{"media", "container", "varchar(128)"},
		{"media", "genres", "text"},
		{"media", "series_id", "varchar(128)"},
		{"media", "duplicate_of", "varchar(128)"},
		{"playback_histories", "media_id", "varchar(128)"},
		{"favorites", "media_id", "varchar(128)"},
		{"playlist_items", "media_id", "varchar(128)"},
	}
	for _, change := range changes {
		current, found, err := postgresColumnType(db, change.table, change.column)
		if err != nil {
			return err
		}
		if !found || current == change.target {
			continue
		}
		stmt := "ALTER TABLE " + quoteIdent(change.table) +
			" ALTER COLUMN " + quoteIdent(change.column) + " TYPE " + change.target
		if err := db.Exec(stmt).Error; err != nil {
			return err
		}
	}
	return nil
}

// postgresColumnType 返回列在当前 schema 下的规范化类型描述，例如
// "varchar(128)" / "text"。列不存在时 found 为 false。
func postgresColumnType(db *gorm.DB, table, column string) (value string, found bool, err error) {
	var row struct {
		DataType  string
		MaxLength *int64
	}
	if err := db.Raw(`
SELECT data_type AS data_type, character_maximum_length AS max_length
FROM information_schema.columns
WHERE table_schema = current_schema() AND table_name = ? AND column_name = ?
`, table, column).Scan(&row).Error; err != nil {
		return "", false, fmt.Errorf("inspect postgres column %s.%s: %w", table, column, err)
	}
	dataType := strings.ToLower(strings.TrimSpace(row.DataType))
	if dataType == "" {
		return "", false, nil
	}
	// information_schema 用的是 SQL 标准名，映射回 GORM 标签里的写法再比较。
	switch dataType {
	case "character varying", "varchar":
		dataType = "varchar"
	}
	if row.MaxLength != nil && *row.MaxLength > 0 {
		dataType = fmt.Sprintf("%s(%d)", dataType, *row.MaxLength)
	}
	return dataType, true, nil
}

func ensurePerformanceIndexes(db *gorm.DB) error {
	statements := []string{
		// 完整多级排序索引：媒体库按上映时间分页的 ORDER BY
		// (release_date, year, updated_at, created_at, id) DESC 与索引列完全一致，
		// LIMIT 分页沿索引顺序直取，免去对整库行做临时 B-tree 排序。
		`CREATE INDEX IF NOT EXISTS idx_media_library_recent_active ON media(library_id, release_date DESC, year DESC, updated_at DESC, created_at DESC, id DESC) WHERE deleted_at IS NULL`,
		// 旧的两键前缀索引被上面的完整排序索引完全覆盖，删除以降低写放大。
		`DROP INDEX IF EXISTS idx_media_library_release_active`,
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
	}

	statements = append(statements,
		`CREATE INDEX IF NOT EXISTS idx_media_title_active ON media(title) WHERE deleted_at IS NULL`,
		`CREATE INDEX IF NOT EXISTS idx_media_original_name_active ON media(original_name) WHERE deleted_at IS NULL`,
	)

	for _, stmt := range statements {
		if err := db.Exec(stmt).Error; err != nil {
			return err
		}
	}
	return nil
}
