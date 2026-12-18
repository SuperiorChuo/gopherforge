package agentcore

import (
	"context"

	"gorm.io/gorm"
)

// AccessScope enforces intra-tenant owner/department isolation on Agent runs,
// sessions, and approvals. The zero value (Enforced=false) is unrestricted for
// internal background workers and services; HTTP handlers MUST attach an
// enforced scope resolved from the authenticated caller.
type AccessScope struct {
	Enforced      bool
	All           bool
	UserID        uint64
	DepartmentIDs []uint
}

type accessScopeContextKey struct{}

// WithAccessScope attaches an Agent resource AccessScope to ctx.
func WithAccessScope(ctx context.Context, scope AccessScope) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, accessScopeContextKey{}, scope)
}

// AccessScopeFromContext returns the AccessScope carried by ctx, if any.
func AccessScopeFromContext(ctx context.Context) (AccessScope, bool) {
	if ctx == nil {
		return AccessScope{}, false
	}
	scope, ok := ctx.Value(accessScopeContextKey{}).(AccessScope)
	return scope, ok
}

func applyOwnerScope(query *gorm.DB, ctx context.Context, ownerColumn string) *gorm.DB {
	scope, ok := AccessScopeFromContext(ctx)
	if !ok || !scope.Enforced || scope.All {
		return query
	}
	if len(scope.DepartmentIDs) > 0 {
		return query.Where(ownerColumn+" IN (SELECT id FROM users WHERE department_id IN ?)", scope.DepartmentIDs)
	}
	if scope.UserID > 0 {
		return query.Where(ownerColumn+" = ?", scope.UserID)
	}
	return query.Where("1 = 0")
}

func applyApprovalOwnerScope(query *gorm.DB, ctx context.Context, tenantID uint) *gorm.DB {
	scope, ok := AccessScopeFromContext(ctx)
	if !ok || !scope.Enforced || scope.All {
		return query
	}
	if len(scope.DepartmentIDs) > 0 {
		return query.Where(
			"run_id IN (SELECT id FROM agent_runs WHERE tenant_id = ? AND requested_by IN (SELECT id FROM users WHERE department_id IN ?))",
			tenantID, scope.DepartmentIDs,
		)
	}
	if scope.UserID > 0 {
		return query.Where(
			"run_id IN (SELECT id FROM agent_runs WHERE tenant_id = ? AND requested_by = ?)",
			tenantID, scope.UserID,
		)
	}
	return query.Where("1 = 0")
}

func canAttachToOwner(ctx context.Context, callerID, resourceOwnerID uint64) bool {
	if callerID > 0 && resourceOwnerID == callerID {
		return true
	}
	scope, ok := AccessScopeFromContext(ctx)
	return ok && scope.Enforced && scope.All
}
