package store

import (
	"context"
	"testing"

	"github.com/go-admin-kit/services/shared/pkg/tenant"
	"gorm.io/gorm"
)

func TestExplicitIMTenantReachesQueriesAndWrites(t *testing.T) {
	st := newTestStore(t)
	var scope []uint
	if err := st.db.Callback().Query().Before("gorm:query").Register("test:capture_tenant", func(tx *gorm.DB) { scope = append(scope, tenant.FromContext(tx.Statement.Context)) }); err != nil {
		t.Fatal(err)
	}
	if _, err := st.ListSites(7); err != nil {
		t.Fatal(err)
	}
	if _, err := st.ListSites(0); err != nil {
		t.Fatal(err)
	}
	if len(scope) != 2 || scope[0] != 7 || scope[1] != 0 {
		t.Fatalf("site scopes=%v", scope)
	}
	ctx := tenant.WithContext(context.Background(), 7)
	if _, err := st.CreateQuickReply(ctx, 8, 12, "Title", "Body"); err == nil {
		t.Fatal("conflicting request scope accepted")
	}
	if _, err := st.CreateQuickReply(ctx, 7, 12, "Title", "Body"); err != nil {
		t.Fatal(err)
	}
	rows, err := st.ListQuickReplies(8)
	if err != nil || len(rows) != 0 {
		t.Fatalf("rows=%+v err=%v", rows, err)
	}
}
