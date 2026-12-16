package api

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	notifyv1 "github.com/go-admin-kit/services/api/gen/notify/v1"
	"github.com/go-admin-kit/services/notify/internal/model"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestAtomicInternalSendRetryFromEitherTransport(t *testing.T) {
	srv, r := coreServer(t)
	tpl := apiTemplate(t, srv, 2, "atomic.delivery", "inbox,email")
	db := srv.Store.DB()
	mustExec := func(query string) {
		t.Helper()
		if err := db.Exec(query).Error; err != nil {
			t.Fatal(err)
		}
	}
	count := func(m any) int64 {
		t.Helper()
		var n int64
		if err := db.Model(m).Where("ref_id = ?", "same-event").Count(&n).Error; err != nil {
			t.Fatal(err)
		}
		return n
	}
	const body = `{"tenant_id":2,"user_id":20,"template_code":"atomic.delivery","ref_type":"case","ref_id":"same-event"}`
	g := NewNotifyGRPC(srv)
	req := &notifyv1.InternalSendRequest{TenantId: 2, UserId: 20, TemplateCode: tpl.Code, RefType: "case", RefId: "same-event"}
	mustExec("CREATE TRIGGER reject_queue BEFORE INSERT ON notify_outbox_jobs BEGIN SELECT RAISE(ABORT,'unavailable'); END")
	if w := postInternalSend(r, body); w.Code != http.StatusServiceUnavailable {
		t.Fatalf("HTTP write failure: %v %s", w.Code, w.Body)
	}
	if _, err := g.InternalSend(context.Background(), req); status.Code(err) != codes.Unavailable {
		t.Fatalf("gRPC write failure: %v", err)
	}
	if inbox, jobs := count(&model.Message{}), count(&model.OutboxJob{}); inbox != 0 || jobs != 0 {
		t.Fatalf("partial commit: inbox=%d jobs=%d", inbox, jobs)
	}
	mustExec("DROP TRIGGER reject_queue")
	reply, err := g.InternalSend(context.Background(), req)
	if err != nil || reply.Created != 1 {
		t.Fatalf("gRPC retry: %+v %v", reply, err)
	}
	w := postInternalSend(r, body)
	var data struct {
		Data struct{ Created, Skipped, Queued int }
	}
	if err := json.Unmarshal(w.Body.Bytes(), &data); err != nil || w.Code != 200 || data.Data.Created != 0 || data.Data.Skipped != 1 || data.Data.Queued != 0 {
		t.Fatalf("HTTP retry: %d %s", w.Code, w.Body)
	}
	if inbox, jobs := count(&model.Message{}), count(&model.OutboxJob{}); inbox != 1 || jobs != 1 {
		t.Fatalf("retry: inbox=%d jobs=%d", inbox, jobs)
	}
}

func TestRetryExistingInboxAddsOnlyMissingChannels(t *testing.T) {
	srv, r := coreServer(t)
	db := srv.Store.DB()
	message := model.Message{TenantID: 2, UserID: 20, Title: "existing", Content: "existing", RefType: "legacy", RefID: "42"}
	if err := db.Create(&message).Error; err != nil {
		t.Fatal(err)
	}
	receipt := model.DeliveryLog{TenantID: 2, UserID: 20, MessageID: message.ID, Channel: "email", Status: "sent", RefType: "legacy", RefID: "42"}
	if err := db.Create(&receipt).Error; err != nil {
		t.Fatal(err)
	}
	const body = `{"tenant_id":2,"user_id":20,"title":"existing","ref_type":"legacy","ref_id":"42","channels":["inbox","email","sms"]}`
	for _, wanted := range []int{1, 0} {
		w := postInternalSend(r, body)
		var reply struct {
			Data struct{ Skipped, Created, Queued, Dropped int }
		}
		if err := json.Unmarshal(w.Body.Bytes(), &reply); err != nil || w.Code != 200 || reply.Data.Skipped != 1 || reply.Data.Created != 0 || reply.Data.Queued != wanted || reply.Data.Dropped != 0 {
			t.Fatalf("repair ref: %d %s", w.Code, w.Body)
		}
	}
	var jobs []model.OutboxJob
	if err := db.Where("ref_id = ?", "42").Find(&jobs).Error; err != nil || len(jobs) != 1 || jobs[0].Channels != "sms" || jobs[0].MessageID != message.ID {
		t.Fatalf("repair jobs=%+v err=%v", jobs, err)
	}
}
