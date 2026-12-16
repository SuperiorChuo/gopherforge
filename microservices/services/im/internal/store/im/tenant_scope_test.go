package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/go-admin-kit/services/im/internal/model"
	"github.com/go-admin-kit/services/shared/pkg/dbscope"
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
	if leaked, err := st.ListSites(0); !errors.Is(err, dbscope.ErrTenantRequired) || len(leaked) != 0 {
		t.Fatalf("ListSites(0) = (%d, %v), want ErrTenantRequired", len(leaked), err)
	}
	// Zero-tenant call must fail closed without issuing a DB query.
	if len(scope) != 1 || scope[0] != 7 {
		t.Fatalf("site scopes=%v, want [7]", scope)
	}
	ctx := tenant.WithContext(context.Background(), 7)
	if _, err := st.CreateQuickReply(ctx, 8, 12, "Title", "Body"); !errors.Is(err, dbscope.ErrTenantConflict) {
		t.Fatalf("conflicting request scope err=%v, want ErrTenantConflict", err)
	}
	if _, err := st.CreateQuickReply(ctx, 7, 12, "Title", "Body"); err != nil {
		t.Fatal(err)
	}
	rows, err := st.ListQuickReplies(8)
	if err != nil || len(rows) != 0 {
		t.Fatalf("rows=%+v err=%v", rows, err)
	}
}

func TestIMZeroTenantFailsClosedAndCrossTenantWorkersSucceed(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()

	// Seed tenant 1 and tenant 2 data so any unscoped query would leak rows.
	site1, err := st.CreateSite(ctx, 1, SiteCreate{Name: "t1-site"})
	if err != nil {
		t.Fatal(err)
	}
	site2, err := st.CreateSite(ctx, 2, SiteCreate{Name: "t2-site"})
	if err != nil {
		t.Fatal(err)
	}
	sg1, err := st.CreateSkillGroup(ctx, SkillGroupInput{TenantID: 1, Name: "t1-sg", Code: "t1-sg"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateSkillGroup(ctx, SkillGroupInput{TenantID: 2, Name: "t2-sg", Code: "t2-sg"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpsertPresence(501, "online", "t1-agent"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpsertAgentSkill(ctx, 501, sg1.ID, 5, 1); err != nil {
		t.Fatal(err)
	}
	v1, err := st.UpsertVisitor(site1.ID, "guest-1", "v1")
	if err != nil {
		t.Fatal(err)
	}
	conv1, err := st.CreateConversation(1, site1.ID, v1.ID, "h5", "{}", &sg1.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	v2, err := st.UpsertVisitor(site2.ID, "guest-2", "v2")
	if err != nil {
		t.Fatal(err)
	}
	conv2, err := st.CreateConversation(2, site2.ID, v2.ID, "h5", "{}", nil, false)
	if err != nil {
		t.Fatal(err)
	}

	// Zero-tenant calls on every tenant-scoped method must fail closed with ErrTenantRequired.
	if got, err := st.ListSites(0); !errors.Is(err, dbscope.ErrTenantRequired) || len(got) != 0 {
		t.Fatalf("ListSites(0) = (%d, %v), want ErrTenantRequired", len(got), err)
	}
	if _, err := st.GetSiteForTenant(site1.ID, 0); !errors.Is(err, dbscope.ErrTenantRequired) {
		t.Fatalf("GetSiteForTenant(0) err=%v, want ErrTenantRequired", err)
	}
	if _, err := st.CreateSite(ctx, 0, SiteCreate{Name: "bad"}); !errors.Is(err, dbscope.ErrTenantRequired) {
		t.Fatalf("CreateSite(0) err=%v, want ErrTenantRequired", err)
	}
	if got, err := st.ListSkillGroups(0); !errors.Is(err, dbscope.ErrTenantRequired) || len(got) != 0 {
		t.Fatalf("ListSkillGroups(0) = (%d, %v), want ErrTenantRequired", len(got), err)
	}
	if _, err := st.CreateSkillGroup(ctx, SkillGroupInput{TenantID: 0, Name: "bad", Code: "bad"}); !errors.Is(err, dbscope.ErrTenantRequired) {
		t.Fatalf("CreateSkillGroup(0) err=%v, want ErrTenantRequired", err)
	}
	if got, err := st.ListPresence(0, "online"); !errors.Is(err, dbscope.ErrTenantRequired) || len(got) != 0 {
		t.Fatalf("ListPresence(0) = (%d, %v), want ErrTenantRequired", len(got), err)
	}
	if n, err := st.OnlineAgentCount(0); !errors.Is(err, dbscope.ErrTenantRequired) || n != 0 {
		t.Fatalf("OnlineAgentCount(0) = (%d, %v), want ErrTenantRequired", n, err)
	}
	if _, err := st.CreateConversation(0, site1.ID, v1.ID, "h5", "{}", nil, false); !errors.Is(err, dbscope.ErrTenantRequired) {
		t.Fatalf("CreateConversation(0) err=%v, want ErrTenantRequired", err)
	}
	if _, err := st.EnsureOpenConversation(0, site1.ID, v1.ID, "h5", "{}", nil, false); !errors.Is(err, dbscope.ErrTenantRequired) {
		t.Fatalf("EnsureOpenConversation(0) err=%v, want ErrTenantRequired", err)
	}
	if got, err := st.ListAgentConversations(0, 0, "all", 0, 10); !errors.Is(err, dbscope.ErrTenantRequired) || len(got) != 0 {
		t.Fatalf("ListAgentConversations(0) = (%d, %v), want ErrTenantRequired", len(got), err)
	}
	if got, err := st.ListQueuedForSkillGroups(0, []uint64{sg1.ID}, 10); !errors.Is(err, dbscope.ErrTenantRequired) || len(got) != 0 {
		t.Fatalf("ListQueuedForSkillGroups(0) = (%d, %v), want ErrTenantRequired", len(got), err)
	}
	if _, _, err := st.ListQAConversations(0, QAFilter{}); !errors.Is(err, dbscope.ErrTenantRequired) {
		t.Fatalf("ListQAConversations(0) err=%v, want ErrTenantRequired", err)
	}
	if _, _, err := st.ListLowRatedConversations(0, LowRatedFilter{}); !errors.Is(err, dbscope.ErrTenantRequired) {
		t.Fatalf("ListLowRatedConversations(0) err=%v, want ErrTenantRequired", err)
	}
	if _, err := st.Stats(0, time.Now().Add(-time.Hour)); !errors.Is(err, dbscope.ErrTenantRequired) {
		t.Fatalf("Stats(0) err=%v, want ErrTenantRequired", err)
	}
	if _, err := st.SupervisorOverview(0); !errors.Is(err, dbscope.ErrTenantRequired) {
		t.Fatalf("SupervisorOverview(0) err=%v, want ErrTenantRequired", err)
	}
	if _, err := st.SearchMessages(0, "hello", 10); !errors.Is(err, dbscope.ErrTenantRequired) {
		t.Fatalf("SearchMessages(0) err=%v, want ErrTenantRequired", err)
	}
	if err := st.CreateKBMiss(&model.KBMiss{TenantID: 0, Question: "q"}); !errors.Is(err, dbscope.ErrTenantRequired) {
		t.Fatalf("CreateKBMiss(0) err=%v, want ErrTenantRequired", err)
	}
	if _, _, err := st.ListKBMisses(0, KBMissFilter{}); !errors.Is(err, dbscope.ErrTenantRequired) {
		t.Fatalf("ListKBMisses(0) err=%v, want ErrTenantRequired", err)
	}
	if _, err := st.KBStats(0, 7); !errors.Is(err, dbscope.ErrTenantRequired) {
		t.Fatalf("KBStats(0) err=%v, want ErrTenantRequired", err)
	}
	if _, _, err := st.ListSensitiveWords(0, SensitiveWordFilter{}); !errors.Is(err, dbscope.ErrTenantRequired) {
		t.Fatalf("ListSensitiveWords(0) err=%v, want ErrTenantRequired", err)
	}
	if _, _, err := st.CreateSensitiveWords(ctx, 0, 1, []string{"badword"}, "mask", ""); !errors.Is(err, dbscope.ErrTenantRequired) {
		t.Fatalf("CreateSensitiveWords(0) err=%v, want ErrTenantRequired", err)
	}
	if _, err := st.ListEnabledSensitiveWords(0); !errors.Is(err, dbscope.ErrTenantRequired) {
		t.Fatalf("ListEnabledSensitiveWords(0) err=%v, want ErrTenantRequired", err)
	}

	// Legitimate public bootstrap and cross-tenant background workers keep working with explicit scope.
	var sawCrossTenant bool
	if err := st.db.Callback().Query().Before("gorm:query").Register("test:im_cross_tenant", func(tx *gorm.DB) {
		if dbscope.IsCrossTenant(tx.Statement.Context) {
			sawCrossTenant = true
		}
	}); err != nil {
		t.Fatal(err)
	}
	if got, err := st.GetSiteByAppKey(site2.AppKey); err != nil || got.ID != site2.ID {
		t.Fatalf("GetSiteByAppKey = (%+v, %v), want site2", got, err)
	}
	if !sawCrossTenant {
		t.Fatal("GetSiteByAppKey did not set explicit cross-tenant system scope")
	}

	sawCrossTenant = false
	if got, err := st.GetConversationByPublicID(conv2.PublicID.String()); err != nil || got.ID != conv2.ID {
		t.Fatalf("GetConversationByPublicID = (%+v, %v), want conv2", got, err)
	}
	if !sawCrossTenant {
		t.Fatal("GetConversationByPublicID did not set explicit cross-tenant system scope")
	}

	// Age both tenant 1 and tenant 2 conversations and verify idle-timeout + retention workers work across tenants.
	oldTime := time.Now().Add(-2 * time.Hour)
	if err := dbscope.Worker(st.db).Model(&model.Conversation{}).
		Where("id IN ?", []uint64{conv1.ID, conv2.ID}).
		Updates(map[string]any{"created_at": oldTime, "last_message_at": oldTime}).Error; err != nil {
		t.Fatal(err)
	}
	sawCrossTenant = false
	closed, err := st.CloseIdleConversations(time.Hour, 10)
	if err != nil || len(closed) != 2 {
		t.Fatalf("CloseIdleConversations = (%d, %v), want 2", len(closed), err)
	}
	if !sawCrossTenant {
		t.Fatal("CloseIdleConversations did not set explicit worker scope")
	}
	if err := dbscope.Worker(st.db).Model(&model.Conversation{}).
		Where("id IN ?", []uint64{conv1.ID, conv2.ID}).
		Update("closed_at", oldTime).Error; err != nil {
		t.Fatal(err)
	}
	sawCrossTenant = false
	purged, err := st.PurgeExpired(time.Hour, 10)
	if err != nil || purged.Conversations != 2 {
		t.Fatalf("PurgeExpired = (%+v, %v), want 2 conversations", purged, err)
	}
	if !sawCrossTenant {
		t.Fatal("PurgeExpired did not set explicit worker scope")
	}
}
