package agentcore

import (
	"context"

	"gorm.io/gorm"
)

// AccessScope enforces intra-tenant owner/department isolation on Agent runs,
// sessions, and approvals. The zero value (Enforced=false) is unrestricted for
// internal background workers and services; HTTP handlers MUST attach an
// enforced scope resolved from the authenticated caller.
//
// Department-scoped visibility MUST be pre-resolved into AllowedUserIDs (via
// identityclient) by the HTTP/composition layer rather than issuing direct SQL
// queries against the identity users table inside agentcore.
type AccessScope struct {
	Enforced       bool
	All            bool
	UserID         uint64
	AllowedUserIDs []uint64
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

func normalizedAllowedUserIDs(ids []uint64) []uint64 {
	if len(ids) == 0 {
		return nil
	}
	seen := make(map[uint64]struct{}, len(ids))
	out := make([]uint64, 0, len(ids))
	for _, id := range ids {
		if id == 0 {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}

func applyOwnerScope(query *gorm.DB, ctx context.Context, ownerColumn string) *gorm.DB {
	scope, ok := AccessScopeFromContext(ctx)
	if !ok || !scope.Enforced || scope.All {
		return query
	}
	if allowedIDs := normalizedAllowedUserIDs(scope.AllowedUserIDs); len(allowedIDs) > 0 {
		return query.Where(ownerColumn+" IN ?", allowedIDs)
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
	if allowedIDs := normalizedAllowedUserIDs(scope.AllowedUserIDs); len(allowedIDs) > 0 {
		return query.Where(
			"run_id IN (SELECT id FROM agent_runs WHERE tenant_id = ? AND requested_by IN ?)",
			tenantID, allowedIDs,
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
