package system

import (
	"context"
	"errors"
	"testing"

	"github.com/go-admin-kit/services/identity/internal/service/auth"
)

// Delete 的 id==1 守卫在 DB 访问前完成，nil db 即可测。
func TestTenantDeleteRejectsDefaultTenant(t *testing.T) {
	svc := NewTenantServiceWithDB(nil)
	if err := svc.Delete(context.Background(), 1); !errors.Is(err, ErrDefaultTenantLocked) {
		t.Fatalf("Delete(1) err = %v, want ErrDefaultTenantLocked", err)
	}
}

// 随机初始密码必须过密码强度校验（≥8 位、含大小写 + 数字）。
func TestRandomStrongPasswordPassesStrength(t *testing.T) {
	pwd, err := randomStrongPassword()
	if err != nil {
		t.Fatalf("randomStrongPassword: %v", err)
	}
	if len(pwd) < 8 {
		t.Fatalf("password too short: %q", pwd)
	}
	if err := auth.ValidatePasswordStrength(pwd); err != nil {
		t.Fatalf("password %q failed strength: %v", pwd, err)
	}
}

func TestIsPlatformOnlyPermission(t *testing.T) {
	blocked := []string{
		"system:tenant:list",
		"system:tenant:create",
		"system:tenant-package:update",
		"system:setting:update",
		"system:edge-cert:create",
		"system:codegen:write",
		"system:gateway:list",
		"system:monitor:server",
		"system:monitor:mysql",
		"system:monitor:redis",
		"system:job:list",
		"system:job:run",
		"system:alert:list",
		"system:alert:create",
		"monitor:gateway:view",
		"ai:model:list",
		"ai:model:create",
		"ai:model:update",
		"ai:model:delete",
	}
	for _, code := range blocked {
		if !isPlatformOnlyPermission(code) {
			t.Fatalf("isPlatformOnlyPermission(%q) = false, want true", code)
		}
	}
	allowed := []string{
		"system:user:list",
		"system:role:update",
		"system:department:create",
		"ai:chat:use",
		"bpm:task:list",
	}
	for _, code := range allowed {
		if isPlatformOnlyPermission(code) {
			t.Fatalf("isPlatformOnlyPermission(%q) = true, want false", code)
		}
	}
}
