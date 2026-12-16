package system

import (
	"context"

	"github.com/go-admin-kit/services/shared/pkg/dbscope"
)

// requireTenantScope returns either an explicit positive tenant ID or
// crossTenant=true when the caller explicitly opted into dbscope.WithCrossTenant(ctx)
// (or tenant.DisableScope(ctx)). Canceled/expired contexts fail with ctx.Err()
// before tenant enforcement; missing tenant contexts fail closed with
// dbscope.ErrTenantRequired.
func requireTenantScope(ctx context.Context) (uint, bool, error) {
	if ctx != nil && ctx.Err() != nil {
		return 0, false, ctx.Err()
	}
	if dbscope.IsCrossTenant(ctx) {
		return 0, true, nil
	}
	tid, err := dbscope.RequireTenant(ctx)
	if err != nil {
		return 0, false, err
	}
	return tid, false, nil
}
