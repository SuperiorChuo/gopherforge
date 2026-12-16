package store

import (
	"context"
	"testing"

	"github.com/go-admin-kit/services/shared/pkg/tenant"
	"gorm.io/gorm"
)

func TestNotifyTenantAndSharedDefaultReadScopes(t *testing.T) {
	st := newTestStore(t)
	tpl, err := st.CreateTemplate(context.Background(), 1, TemplateCreate{Code: "shared_scope", TitleTpl: "default", BodyTpl: "body", Channels: "inbox", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	var scopes []uint
	if err := st.db.Callback().Query().Before("gorm:query").Register("test:scope_templates", func(tx *gorm.DB) {
		if tx.Statement.Table == "notify_templates" {
			scopes = append(scopes, tenant.FromContext(tx.Statement.Context))
		}
	}); err != nil {
		t.Fatal(err)
	}
	if got, err := st.GetTemplate(tpl.ID, 7); err != nil || got.ID != tpl.ID {
		t.Fatalf("shared lookup %+v %v", got, err)
	}
	if len(scopes) != 2 || scopes[0] != 7 || scopes[1] != 1 {
		t.Fatalf("lookup scopes=%v", scopes)
	}
	ctx := tenant.WithContext(context.Background(), 7)
	if _, err := st.CreateTemplate(ctx, 8, TemplateCreate{Code: "other", TitleTpl: "x", BodyTpl: "body", Channels: "inbox", Enabled: true}); err == nil {
		t.Fatal("conflicting request scope accepted")
	}
}
