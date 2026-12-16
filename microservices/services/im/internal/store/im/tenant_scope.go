package store

import (
	"github.com/go-admin-kit/services/shared/pkg/dbscope"
	"gorm.io/gorm"
)

// Keep the tenant binding on nested store calls, including queries without a context argument.
func (s *Store) withTenant(db *gorm.DB, tenantID uint64) *Store {
	if tenantID != 0 {
		db = dbscope.Tenant(db, tenantID)
	}
	cloned := *s
	cloned.db = db
	return &cloned
}
