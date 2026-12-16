package store

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/go-admin-kit/services/notify/internal/channel"
	"github.com/go-admin-kit/services/notify/internal/model"
	"github.com/go-admin-kit/services/shared/pkg/dbscope"
	"gorm.io/gorm"
)

func createTemplate(t *testing.T, st *Store, tenant uint64, code string) model.Template {
	t.Helper()
	tpl := model.Template{TenantID: tenant, Code: code, TitleTpl: "title {{name}}", BodyTpl: "body {{name}}", LinkTpl: "/{{name}}", Channel: "inbox", Channels: "inbox", Enabled: true}
	if err := st.db.Create(&tpl).Error; err != nil {
		t.Fatal(err)
	}
	return tpl
}

func TestTemplateReadFallbackIsNotWritePermission(t *testing.T) {
	st := newTestStore(t)
	global := createTemplate(t, st, 1, "scope")
	own := createTemplate(t, st, 2, "scope")
	other := createTemplate(t, st, 3, "scope")
	title := "changed"
	for _, id := range []uint64{global.ID, other.ID} {
		if _, err := st.UpdateTemplate(context.Background(), id, 2, TemplateUpdate{TitleTpl: &title}); !errors.Is(err, gorm.ErrRecordNotFound) {
			t.Errorf("tenant 2 modified foreign/shared template %d: %v", id, err)
		}
		var got model.Template
		if err := st.db.First(&got, id).Error; err != nil || got.TitleTpl != "title {{name}}" {
			t.Fatalf("foreign template changed: %+v err=%v", got, err)
		}
	}
	if _, err := st.GetTemplate(global.ID, 2); err != nil {
		t.Fatal("shared template must remain readable:", err)
	}
	if _, err := st.GetTemplate(other.ID, 2); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatal("foreign template readable:", err)
	}
	if _, err := st.UpdateTemplate(context.Background(), global.ID, 0, TemplateUpdate{TitleTpl: &title}); !errors.Is(err, dbscope.ErrTenantRequired) {
		t.Fatalf("zero-tenant update err=%v, want ErrTenantRequired", err)
	}
	for _, tc := range []struct{ id, tenant uint64 }{{global.ID, 1}, {own.ID, 2}} {
		got, err := st.UpdateTemplate(context.Background(), tc.id, tc.tenant, TemplateUpdate{TitleTpl: &title})
		if err != nil || got.TitleTpl != title {
			t.Fatalf("owner update: %+v %v", got, err)
		}
	}
}

func TestTemplatePartialUpdateValidationAndUnicode(t *testing.T) {
	st := newTestStore(t)
	tpl := createTemplate(t, st, 2, "edit")
	title, body, link, channels, enabled := strings.Repeat("工", 300), "  new body  ", strings.Repeat("路", 600), " SMS,unknown,sms,VOICE ", false
	got, err := st.UpdateTemplate(context.Background(), tpl.ID, 2, TemplateUpdate{TitleTpl: &title, BodyTpl: &body, LinkTpl: &link, Channels: &channels, Enabled: &enabled})
	if err != nil {
		t.Fatal(err)
	}
	if !utf8.ValidString(got.TitleTpl) || utf8.RuneCountInString(got.TitleTpl) != 256 || utf8.RuneCountInString(got.LinkTpl) != 512 || !utf8.ValidString(got.LinkTpl) || got.BodyTpl != "new body" || got.Channels != "sms,voice" || got.Channel != "sms" || got.Enabled {
		t.Fatalf("partial update corrupt: %+v", got)
	}
	empty, bad := " ", "changed before invalid body"
	for _, in := range []TemplateUpdate{{TitleTpl: &empty}, {TitleTpl: &bad, BodyTpl: &empty}} {
		if _, err := st.UpdateTemplate(context.Background(), tpl.ID, 2, in); err == nil {
			t.Fatal("invalid template accepted")
		}
		stored, err := st.GetTemplate(tpl.ID, 2)
		if err != nil || stored.TitleTpl != got.TitleTpl {
			t.Fatalf("invalid update partially persisted: %+v %v", stored, err)
		}
	}
	link, channels = "", "bogus"
	got, err = st.UpdateTemplate(context.Background(), tpl.ID, 2, TemplateUpdate{LinkTpl: &link, Channels: &channels})
	if err != nil || got.LinkTpl != "" || got.Channels != "inbox" || got.Channel != "inbox" || got.Enabled {
		t.Fatalf("clear/default or omitted fields: %+v %v", got, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := st.UpdateTemplate(ctx, tpl.ID, 2, TemplateUpdate{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled edit accepted: %v", err)
	}
}

func TestDisabledAndBrokenTemplatesDoNotFallThrough(t *testing.T) {
	for _, mode := range []string{"disabled", "query failure"} {
		t.Run(mode, func(t *testing.T) {
			st := newTestStore(t)
			createTemplate(t, st, 1, "fallback")
			own := createTemplate(t, st, 2, "fallback")
			if mode == "disabled" {
				if err := st.db.Model(&own).Update("enabled", false).Error; err != nil {
					t.Fatal(err)
				}
			} else if err := st.db.Callback().Query().Before("gorm:query").Register("test:template_failure", func(tx *gorm.DB) {
				if tx.Statement.Table == "notify_templates" {
					tx.AddError(errors.New("template lookup unavailable"))
				}
			}); err != nil {
				t.Fatal(err)
			}
			_, singleErr := st.Send(context.Background(), SendInput{TenantID: 2, UserID: 20, TemplateCode: "fallback", Title: "direct bypass"})
			_, batchErr := st.SendBatch(context.Background(), BatchSendInput{TenantID: 2, UserIDs: []uint64{20}, TemplateCode: "fallback", Title: "direct bypass"})
			if singleErr == nil || batchErr == nil {
				t.Errorf("%s silently bypassed: single=%v batch=%v", mode, singleErr, batchErr)
			}
			var n int64
			if err := st.db.Model(&model.Message{}).Count(&n).Error; err != nil || n != 0 {
				t.Fatalf("unexpected messages=%d err=%v", n, err)
			}
		})
	}
}

func TestUnavailableIdentityDoesNotAuthorizeRecipients(t *testing.T) {
	for _, mode := range []string{"http failure", "invalid json", "missing contacts", "unconfigured", "canceled"} {
		t.Run(mode, func(t *testing.T) {
			st := newTestStore(t)
			st.identityResolver = nil // deterministic HTTP fallback, no service discovery
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if mode == "invalid json" {
					_, _ = w.Write([]byte("{broken"))
					return
				}
				if mode == "missing contacts" {
					_, _ = w.Write([]byte(`{"code":500,"message":"owner failed"}`))
					return
				}
				w.WriteHeader(http.StatusServiceUnavailable)
			}))
			t.Cleanup(server.Close)
			st.SetIdentity(server.URL, "test-token")
			if mode == "unconfigured" {
				st.SetIdentity("", "")
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if mode == "canceled" {
				cancel()
			}
			_, singleErr := st.Send(ctx, SendInput{TenantID: 1, UserID: 20, Title: "must reject"})
			_, batchErr := st.SendBatch(ctx, BatchSendInput{TenantID: 1, UserIDs: []uint64{10, 20}, Title: "must reject"})
			if singleErr == nil || batchErr == nil {
				t.Errorf("identity failure hidden: single=%v batch=%v", singleErr, batchErr)
			}
			var n int64
			if err := st.db.Model(&model.Message{}).Count(&n).Error; err != nil || n != 0 {
				t.Fatalf("identity failure persisted %d messages: %v", n, err)
			}
		})
	}
}

func TestFailedDedupeLookupDoesNotSend(t *testing.T) {
	st := newTestStore(t)
	if err := st.db.Callback().Query().Before("gorm:query").Register("test:dedupe_failure", func(tx *gorm.DB) {
		if tx.Statement.Table == "notify_messages" {
			tx.AddError(errors.New("dedupe database unavailable"))
		}
	}); err != nil {
		t.Fatal(err)
	}
	if res, err := st.Send(context.Background(), SendInput{TenantID: 1, UserID: 10, Title: "single", RefType: "ticket", RefID: "lookup"}); err == nil || res != nil {
		t.Fatalf("failed single dedupe accepted: %+v %v", res, err)
	}
	if res, err := st.SendBatch(context.Background(), BatchSendInput{TenantID: 1, UserIDs: []uint64{10}, Title: "batch", RefType: "ticket", RefID: "lookup"}); err == nil || res != nil {
		t.Fatalf("failed batch dedupe accepted: %+v %v", res, err)
	}
	if err := st.db.Callback().Query().Remove("test:dedupe_failure"); err != nil {
		t.Fatal(err)
	}
	var count int64
	if err := st.db.Model(&model.Message{}).Count(&count).Error; err != nil || count != 0 {
		t.Fatalf("failed lookup persisted messages: %d %v", count, err)
	}
}

func TestSendCancellationAtDatabaseStages(t *testing.T) {
	for _, kind := range []string{"single", "batch"} {
		for _, stage := range []string{"template", "dedupe", "write"} {
			t.Run(kind+"/"+stage, func(t *testing.T) {
				// A canceled transaction may discard the SQLite connection;
				// file storage keeps the verification database alive on reconnect.
				st := newTestStore(t, t.TempDir()+"/cancellation.db")
				tpl := createTemplate(t, st, 1, "cancel.stage")
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				hits := 0
				var queryErr error
				if err := st.db.Callback().Query().After("gorm:query").Register("test:canceled_query_result", func(tx *gorm.DB) {
					if (stage == "template" && tx.Statement.Table == "notify_templates") || (stage == "dedupe" && tx.Statement.Table == "notify_messages") {
						queryErr = tx.Error
					}
				}); err != nil {
					t.Fatal(err)
				}
				if err := st.db.Callback().Query().Before("gorm:query").Register("test:cancel_query", func(tx *gorm.DB) {
					if (stage == "template" && tx.Statement.Table == "notify_templates") || (stage == "dedupe" && tx.Statement.Table == "notify_messages") {
						hits++
						cancel()
					}
				}); err != nil {
					t.Fatal(err)
				}
				if err := st.db.Callback().Create().Before("gorm:create").Register("test:cancel_write", func(tx *gorm.DB) {
					if stage == "write" && tx.Statement.Table == "notify_messages" {
						hits++
						cancel()
					}
				}); err != nil {
					t.Fatal(err)
				}
				if kind == "single" {
					res, err := st.Send(ctx, SendInput{TenantID: 1, UserID: 10, TemplateCode: tpl.Code, RefType: "test", RefID: "canceled"})
					if !errors.Is(err, context.Canceled) || res != nil {
						t.Fatalf("database stage ignored cancellation: %+v %v", res, err)
					}
				} else {
					res, err := st.SendBatch(ctx, BatchSendInput{TenantID: 1, UserIDs: []uint64{10}, TemplateCode: tpl.Code, RefType: "test", RefID: "canceled"})
					if !errors.Is(err, context.Canceled) || res != nil {
						t.Fatalf("batch database stage ignored cancellation: %+v %v", res, err)
					}
				}
				if hits != 1 {
					t.Fatalf("cancellation stage not exercised: hits=%d", hits)
				}
				if stage != "write" && !errors.Is(queryErr, context.Canceled) {
					t.Fatalf("target query ignored cancellation: %v", queryErr)
				}
				if err := st.db.Callback().Query().Remove("test:cancel_query"); err != nil {
					t.Fatal(err)
				}
				var count int64
				if err := st.db.Model(&model.Message{}).Count(&count).Error; err != nil || count != 0 {
					t.Fatalf("canceled messages=%d %v", count, err)
				}
			})
		}
	}
}

func TestBatchWriteFailureRollsBackEarlierChunks(t *testing.T) {
	st, _ := newCountingStore(t, 401)
	writes := 0
	if err := st.db.Callback().Create().Before("gorm:create").Register("test:late_batch_failure", func(tx *gorm.DB) {
		if tx.Statement.Table == "notify_messages" {
			writes++
			if writes == 2 {
				tx.AddError(errors.New("injected second batch failure"))
			}
		}
	}); err != nil {
		t.Fatal(err)
	}
	ids := make([]uint64, 401)
	for i := range ids {
		ids[i] = uint64(i + 1)
	}
	res, err := st.SendBatch(context.Background(), BatchSendInput{TenantID: 1, UserIDs: ids, Title: "rollback"})
	if err == nil || res != nil || writes != 2 {
		t.Fatalf("partial batch accepted: %+v writes=%d err=%v", res, writes, err)
	}
	var count int64
	if err := st.db.Model(&model.Message{}).Count(&count).Error; err != nil || count != 0 {
		t.Fatalf("partial batch rows=%d err=%v", count, err)
	}
}

func TestTemplateResolutionPrefersTenantAndLimitsFallback(t *testing.T) {
	st := newTestStore(t)
	platform := createTemplate(t, st, 1, "render")
	own := createTemplate(t, st, 2, "render")
	if err := st.db.Model(&own).Updates(map[string]any{"title_tpl": "tenant {{name}}", "channels": "voice"}).Error; err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		tenant         uint64
		title, channel string
	}{{2, "tenant alice", "voice"}, {3, "title alice", "inbox"}} {
		got, err := st.resolveTemplate(context.Background(), SendInput{TenantID: tc.tenant, TemplateCode: own.Code, Vars: map[string]string{"name": "alice"}})
		if err != nil || got.Title != tc.title || len(got.Channels) != 1 || got.Channels[0] != tc.channel || got.Content != "body alice" || got.Link != "/alice" {
			t.Fatalf("render=%+v err=%v", got, err)
		}
	}
	if err := st.db.Model(&platform).Update("enabled", false).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := st.resolveTemplate(context.Background(), SendInput{TenantID: 3, TemplateCode: platform.Code, Title: "bypass"}); err == nil {
		t.Fatal("disabled fallback bypassed")
	}
	// Preserve the historical missing-template + explicit content fallback.
	got, err := st.resolveTemplate(context.Background(), SendInput{TenantID: 3, TemplateCode: "absent", Title: "direct", Channels: []string{"email"}})
	if err != nil || got.Title != "direct" || len(got.Channels) != 1 || got.Channels[0] != "email" {
		t.Fatalf("direct fallback=%+v %v", got, err)
	}
}

func TestReadStateAndDeliveryLogsAreSelfScoped(t *testing.T) {
	st := newTestStore(t)
	msgs := []model.Message{{TenantID: 1, UserID: 10, Title: "own", Type: "ticket"}, {TenantID: 1, UserID: 20, Title: "other user"}, {TenantID: 2, UserID: 10, Title: "other tenant"}, {TenantID: 1, UserID: 10, Title: "own second", Type: "notice"}}
	if err := st.db.Create(&msgs).Error; err != nil {
		t.Fatal(err)
	}
	for _, id := range []uint64{msgs[1].ID, msgs[2].ID, 999} {
		if err := st.MarkRead(1, 10, id); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.MarkRead(1, 10, msgs[0].ID); err != nil {
		t.Fatal(err)
	}
	var first model.Message
	if err := st.db.First(&first, msgs[0].ID).Error; err != nil || first.ReadAt == nil {
		t.Fatalf("mark read: %+v %v", first, err)
	}
	if err := st.MarkRead(1, 10, msgs[0].ID); err != nil {
		t.Fatal(err)
	}
	var twice model.Message
	if err := st.db.First(&twice, msgs[0].ID).Error; err != nil || !twice.ReadAt.Equal(*first.ReadAt) {
		t.Fatalf("duplicate read changed timestamp: %+v %v", twice, err)
	}
	list, total, err := st.ListMessages(1, 10, ListFilter{UnreadOnly: true, Type: "notice", Page: -1, PageSize: 999})
	if err != nil || total != 1 || len(list) != 1 || list[0].ID != msgs[3].ID {
		t.Fatalf("filtered list: %+v total=%d err=%v", list, total, err)
	}
	if n, err := st.MarkAllRead(1, 10); err != nil || n != 1 {
		t.Fatalf("all read: %d %v", n, err)
	}
	if n, err := st.UnreadCount(1, 10); err != nil || n != 0 {
		t.Fatalf("unread: %d %v", n, err)
	}
	for _, m := range msgs[1:3] {
		var got model.Message
		if err := st.db.First(&got, m.ID).Error; err != nil || got.ReadAt != nil {
			t.Fatalf("foreign message modified: %+v %v", got, err)
		}
	}
	for _, who := range []struct{ tenant, user uint64 }{{1, 10}, {1, 20}, {2, 10}} {
		st.SaveDeliveryLogs(who.tenant, who.user, 0, "scope", "ticket", "1", []channel.Result{{Channel: "sms", Status: "failed", Target: "test-phone", Detail: strings.Repeat("错", 600)}})
	}
	logs, err := st.ListDeliveryLogs(1, 10, 999)
	if err != nil || len(logs) != 1 || logs[0].UserID != 10 || logs[0].TenantID != 1 || !utf8.ValidString(logs[0].Detail) || utf8.RuneCountInString(logs[0].Detail) != 500 {
		t.Fatalf("self logs or Unicode detail: %+v %v", logs, err)
	}
	logs, total, err = st.ListAllDeliveryLogs(1, "sms", "failed", "scope", -1, 999)
	if err != nil || total != 2 || len(logs) != 2 {
		t.Fatalf("tenant admin logs: %+v total=%d err=%v", logs, total, err)
	}
}
