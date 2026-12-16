package ai

import (
	"context"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/go-admin-kit/services/shared/pkg/tenant"
	"gorm.io/gorm"
)

func TestInsightsOnlyAggregateTheRequestTenant(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	pool.SetMaxOpenConns(1)
	defer pool.Close()
	for _, q := range []string{
		"CREATE TABLE login_logs(tenant_id INTEGER, status INTEGER, ip TEXT, message TEXT, created_at DATETIME)",
		"CREATE TABLE operation_logs(tenant_id INTEGER, status INTEGER, module TEXT, username TEXT, created_at DATETIME)",
		"INSERT INTO login_logs VALUES (7,1,'a','','2026-01-02'),(7,0,'b','own reason','2026-01-02'),(8,0,'c','other reason','2026-01-02'),(0,0,'x','global reason','2026-01-02'),(7,0,'x','expired','2020-01-01')",
		"INSERT INTO operation_logs VALUES (7,400,'own module','own actor','2026-01-02'),(8,500,'other module','other actor','2026-01-02'),(0,500,'global','global','2026-01-02')",
	} {
		if err := db.Exec(q).Error; err != nil {
			t.Fatal(err)
		}
	}
	dao := NewInsightDAO(db)
	since := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	ctx := tenant.WithContext(context.Background(), 7)
	login, err := dao.LoginStatsSinceContext(ctx, since)
	if err != nil || login.Total != 2 || login.Success != 1 || login.Failed != 1 || login.UniqueIPs != 2 || len(login.FailureReasons) != 1 || login.FailureReasons[0] != (NameCount{"own reason", 1}) {
		t.Fatalf("login stats %+v, err %v", login, err)
	}
	ops, err := dao.OperationStatsSinceContext(ctx, since)
	if err != nil || ops.Total != 1 || ops.ErrorRows != 1 || len(ops.ByActor) != 1 || ops.ByActor[0] != (NameCount{"own actor", 1}) || len(ops.ByModule) != 1 || ops.ByModule[0] != (NameCount{"own module", 1}) {
		t.Fatalf("operation stats %+v, err %v", ops, err)
	}
	if _, err := dao.LoginStatsSinceContext(context.Background(), since); err == nil {
		t.Fatal("login insight requires a tenant")
	}
	if _, err := dao.OperationStatsSinceContext(context.Background(), since); err == nil {
		t.Fatal("operation insight requires a tenant")
	}
}
