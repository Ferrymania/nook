package repository

import (
	"sync/atomic"

	"gorm.io/gorm"
)

// queueChanges is local to one queue in the running server. Read Version before
// selecting a page so a concurrent write cannot be hidden by a newer version.
type queueChanges struct {
	version  atomic.Uint64
	OnChange func()
}

func (q *queueChanges) Version() uint64 { return q.version.Load() }

// NotifyChange is called on the original repository after an explicit transaction
// commits. Temporary repositories created with New(tx) have no listeners.
func (q *queueChanges) NotifyChange() {
	q.version.Add(1)
	if q.OnChange != nil {
		q.OnChange()
	}
}

func (q *queueChanges) afterWrite(result *gorm.DB) error {
	if result.Error == nil && result.RowsAffected > 0 {
		q.NotifyChange()
	}
	return result.Error
}
