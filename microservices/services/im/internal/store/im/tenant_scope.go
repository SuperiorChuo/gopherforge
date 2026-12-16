package store

import (
	"github.com/go-admin-kit/services/shared/pkg/dbscope"
	"github.com/go-admin-kit/services/shared/pkg/tenant"
	"gorm.io/gorm"
)

// Keep the tenant binding on nested store calls, including queries without a context argument.
// Zero tenantID fails closed with dbscope.ErrTenantRequired.
func (s *Store) withTenant(db *gorm.DB, tenantID uint64) *Store {
	cloned := *s
	cloned.db = dbscope.Tenant(db, tenantID)
	return &cloned
}

// withSystem explicitly opts into cross-tenant system execution (public widget
// bootstrap, startup migrations/seed, explicit platform-wide lookups).
func (s *Store) withSystem(db *gorm.DB) *Store {
	cloned := *s
	cloned.db = dbscope.System(db)
	return &cloned
}

// withWorker explicitly opts into cross-tenant background worker execution
// (retention purge, idle-timeout sweep).
func (s *Store) withWorker(db *gorm.DB) *Store {
	cloned := *s
	cloned.db = dbscope.Worker(db)
	return &cloned
}

// preserveOrSystem preserves an active tenant or cross-tenant binding on db
// (such as nested calls inside withTenant), and otherwise explicitly opts into
// dbscope.System for ID/UUID-addressed lookups invoked after caller-side auth.
func preserveOrSystem(db *gorm.DB) *gorm.DB {
	if db == nil {
		return nil
	}
	if db.Statement != nil && (tenant.FromContext(db.Statement.Context) > 0 || dbscope.IsCrossTenant(db.Statement.Context)) {
		return db
	}
	return dbscope.System(db)
}
