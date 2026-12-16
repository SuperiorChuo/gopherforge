package store

import (
	"github.com/go-admin-kit/services/shared/pkg/dbscope"
	"gorm.io/gorm"
)

// Keep the tenant binding on nested store calls, including queries without a context argument.
// Zero tenantID fails closed with dbscope.ErrTenantRequired.
func (s *Store) withTenant(db *gorm.DB, tenantID uint64) *Store {
	cloned := *s
	cloned.db = dbscope.Tenant(db, tenantID)
	return &cloned
}

// withSystem explicitly opts into cross-tenant system execution (platform-admin views, startup backfill).
func (s *Store) withSystem(db *gorm.DB) *Store {
	cloned := *s
	cloned.db = dbscope.System(db)
	return &cloned
}

// withWorker explicitly opts into cross-tenant background worker execution (outbox dispatch).
func (s *Store) withWorker(db *gorm.DB) *Store {
	cloned := *s
	cloned.db = dbscope.Worker(db)
	return &cloned
}
