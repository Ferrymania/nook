package repository

import (
	"strings"

	"gorm.io/gorm"
)

func NormalizeQueuePage(page, pageSize int) (int, int) {
	if page < 1 {
		page = 1
	}
	if pageSize <= 0 || pageSize > 200 {
		pageSize = 50
	}
	return page, pageSize
}

func taskStatusScope(db *gorm.DB, status string) *gorm.DB {
	if status = strings.TrimSpace(status); status != "" && status != "all" {
		return db.Where("status = ?", status)
	}
	return db
}

// 先按相同条件统计、分页，避免总数与搜索结果不一致。
func listQueueTasks[T any](q *gorm.DB, page, pageSize int) ([]T, int64, error) {
	page, pageSize = NormalizeQueuePage(page, pageSize)
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var rows []T
	err := q.Order("created_at desc, id desc").
		Offset((page - 1) * pageSize).Limit(pageSize).
		Find(&rows).Error
	return rows, total, err
}
