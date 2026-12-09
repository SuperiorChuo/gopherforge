package dao

import (
	"context"
	"fmt"
	"testing"

	localmodel "github.com/go-admin-kit/services/ai/internal/model"
	"github.com/go-admin-kit/services/internal/testdb"
	"github.com/go-admin-kit/services/shared/pkg/fullread"
	"github.com/go-admin-kit/services/shared/pkg/tenant"
)

func TestCompleteSetAIModelsAndQuotas(t *testing.T) {
	db := testdb.Open(t, &localmodel.AIModel{}, &localmodel.AIQuota{})
	const count = fullread.BatchSize*2 + 1
	models := make([]localmodel.AIModel, 0, count)
	quotas := make([]localmodel.AIQuota, 0, count)
	for i := 1; i <= count; i++ {
		id := uint64(i)
		models = append(models, localmodel.AIModel{Name: fmt.Sprintf("model-%d", i), Sort: count - i, Status: 1, Capabilities: []string{"chat"}})
		quotas = append(quotas, localmodel.AIQuota{Scope: "user", ScopeID: &id})
	}
	for _, rows := range []any{&models, &quotas} {
		if err := db.CreateInBatches(rows, fullread.BatchSize).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Create(&localmodel.AIModel{Name: "disabled", Status: 2}).Error; err != nil {
		t.Fatal(err)
	}
	if err := tenant.Register(db); err != nil {
		t.Fatal(err)
	}
	ctx := tenant.WithContext(context.Background(), 7)
	testdb.Batches(t, db, func() {
		got, err := NewAIModelDAO(db).ListEnabled(ctx)
		if err != nil || len(got) != count {
			t.Fatalf("models=%d %v", len(got), err)
		}
		for i, row := range got {
			if row.Sort != i || len(row.Capabilities) != 1 || row.Capabilities[0] != "chat" {
				t.Fatalf("model %d: %+v", i, row)
			}
		}
	})
	// Quotas retain the user-owner subquery, not just platform-admin full reads.
	if err := db.Exec("CREATE TABLE users (id BIGINT PRIMARY KEY, tenant_id BIGINT, deleted_at TIMESTAMP)").Error; err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= count; i++ {
		if err := db.Exec("INSERT INTO users (id,tenant_id) VALUES (?,7)", i).Error; err != nil {
			t.Fatal(err)
		}
	}
	otherID := uint64(count + 1)
	if err := db.Exec("INSERT INTO users (id,tenant_id) VALUES (?,8)", otherID).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&localmodel.AIQuota{Scope: "user", ScopeID: &otherID}).Error; err != nil {
		t.Fatal(err)
	}
	testdb.Batches(t, db, func() {
		got, err := NewAIQuotaDAO(db).List(ctx, "user")
		if err != nil || len(got) != count {
			t.Fatalf("quotas=%d %v", len(got), err)
		}
		for i, row := range got {
			if row.Scope != "user" || row.ScopeID == nil || *row.ScopeID != uint64(i+1) {
				t.Fatalf("quota %d: %+v", i, row)
			}
		}
	})
}
