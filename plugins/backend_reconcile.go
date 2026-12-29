package plugins

import (
	"context"
	"database/sql"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"time"
)

// A short-lived, independently committed dispatch fence survives rollbacks
// of an order transaction or process loss immediately after a provider write.
type DispatchFence struct {
	Provider     string `gorm:"primaryKey"`
	Domain       string `gorm:"primaryKey"`
	IntentDigest string
	CreatedAt    time.Time
}

func (DispatchFence) TableName() string { return "registrar_dispatches" }
func independentLedger(ctx context.Context, db *gorm.DB) (*gorm.DB, error) {
	if db == nil {
		return nil, ErrBackendUnknown
	}
	pool, e := db.DB()
	if e != nil {
		return nil, ErrBackendUnknown
	}
	independent := db.Session(&gorm.Session{NewDB: true, Initialized: true, Context: ctx})
	if _, inTx := db.Statement.ConnPool.(*sql.Tx); inTx && db.Dialector.Name() != "postgres" {
		// SQLite cannot perform a durable second-writer transaction while an
		// order holds its database lock. Do not send a write without its fence.
		return nil, ErrBackendUnknown
	}
	independent.Statement.ConnPool = pool
	// Initialized sessions reuse their mutable Statement by design. Return a
	// fresh chain for each operation, retaining the independent connection pool.
	return independent.Session(&gorm.Session{NewDB: true}), nil
}
func fenceMatches(db *gorm.DB, p, d, hash string) (found, match bool, e error) {
	var row DispatchFence
	r := db.Where("provider = ? AND domain = ?", p, d).Limit(1).Find(&row)
	return r.RowsAffected == 1, row.IntentDigest == hash, r.Error
}
func beginDispatch(db *gorm.DB, p, domain, hash string) bool {
	r := db.Clauses(clause.OnConflict{DoNothing: true}).Create(&DispatchFence{Provider: p, Domain: domain, IntentDigest: hash, CreatedAt: time.Now().UTC()})
	return r.Error == nil && r.RowsAffected == 1
}
func endDispatch(db *gorm.DB, p, domain, hash string) error {
	r := db.Where("provider=? AND domain=? AND intent_digest=?", p, domain, hash).Delete(&DispatchFence{})
	if r.Error != nil || r.RowsAffected != 1 {
		return ErrBackendUnknown
	}
	return nil
}
