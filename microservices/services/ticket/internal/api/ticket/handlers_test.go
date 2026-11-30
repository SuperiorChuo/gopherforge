package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/go-admin-kit/services/shared/pkg/audittrail"
	"github.com/go-admin-kit/services/ticket/internal/model"
	store "github.com/go-admin-kit/services/ticket/internal/store/ticket"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// Match the real audit sink: exercise the production middleware and plugin,
// not handlers with identity or audit callbacks bypassed.
type testAuditLog struct {
	ID                                               uint64 `gorm:"primaryKey"`
	TenantID                                         uint64
	ActorType, ActorID, Action, TargetType, TargetID string
	BeforeJSON, AfterJSON, Summary                   string
	CreatedAt                                        string
}

func (testAuditLog) TableName() string { return "audit_logs" }

func apiFixture(t *testing.T) (*store.Store, *gin.Engine) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "ticket.db")), &gorm.Config{PrepareStmt: true, Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	st, err := store.NewWithDB(db)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&testAuditLog{}); err != nil {
		t.Fatal(err)
	}
	if err := audittrail.Register(db, audittrail.Config{Targets: []audittrail.Target{
		{Model: &model.Ticket{}, Table: "ticket_tickets", TargetType: "ticket", TenantField: "tenant_id", SnapshotFields: []string{"ID", "TenantID", "Title", "Status", "AssigneeUserID", "DueAt"}},
		{Model: &model.TicketEvent{}, Table: "ticket_events", TargetType: "ticket_event", TenantField: "tenant_id", SnapshotFields: []string{"ID", "TenantID", "TicketID", "Kind", "ByUserID"}},
	}}); err != nil {
		t.Fatal(err)
	}
	r := gin.New()
	(&Server{Store: st}).RegisterRoutes(r)
	return st, r
}

func request(t *testing.T, r http.Handler, method, path, body string, tenant uint64, permission string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	if tenant != 0 {
		req.Header.Set("X-Auth-User-ID", "10")
		req.Header.Set("X-Auth-Tenant-ID", fmt.Sprint(tenant))
		req.Header.Set("X-Auth-Permissions", permission)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func createAPI(t *testing.T, r http.Handler) model.Ticket {
	t.Helper()
	w := request(t, r, "POST", "/api/v1/ticket/tickets", `{"title":"original"}`, 7, "ticket:write")
	return ticketResponse(t, w)
}
func ticketResponse(t *testing.T, w *httptest.ResponseRecorder) model.Ticket {
	t.Helper()
	if w.Code != 200 {
		t.Fatalf("status=%d body=%s", w.Code, w.Body)
	}
	var out struct {
		Code int          `json:"code"`
		Data model.Ticket `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Code != 200 || out.Data.ID == 0 {
		t.Fatalf("invalid success envelope: %s", w.Body)
	}
	return out.Data
}
func rows(t *testing.T, st *store.Store, m any) int64 {
	t.Helper()
	var n int64
	if err := st.DB().Model(m).Count(&n).Error; err != nil {
		t.Fatal(err)
	}
	return n
}
func jobs(t *testing.T, st *store.Store) []model.NotificationJob {
	t.Helper()
	var out []model.NotificationJob
	if err := st.DB().Order("id").Limit(100).Find(&out).Error; err != nil {
		t.Fatal(err)
	}
	return out
}

func TestTicketWriteLifecycle(t *testing.T) {
	st, r := apiFixture(t)
	tk := createAPI(t, r)
	path := fmt.Sprintf("/api/v1/ticket/tickets/%d", tk.ID)
	updated := ticketResponse(t, request(t, r, "PUT", path, `{"title":" edited ","description":"detail","priority":"high","customer_id":42,"contact_name":" A ","contact_phone":"100","due_at":"2030-02-03"}`, 7, "ticket:write"))
	if updated.Title != "edited" || updated.CustomerID != 42 || updated.ContactName != "A" || updated.DueAt == nil {
		t.Fatalf("update=%+v", updated)
	}
	cleared := ticketResponse(t, request(t, r, "PUT", path, `{"due_at":""}`, 7, "ticket:write"))
	if cleared.DueAt != nil {
		t.Fatal("deadline not cleared")
	}
	assigned := ticketResponse(t, request(t, r, "POST", path+"/assign", `{"assignee_user_id":20}`, 7, "ticket:write"))
	if assigned.Status != model.StatusInProgress || assigned.AssigneeUserID != 20 {
		t.Fatalf("assign=%+v", assigned)
	}
	for _, status := range []string{"resolved", "closed", "open"} {
		got := ticketResponse(t, request(t, r, "POST", path+"/status", fmt.Sprintf(`{"status":%q,"note":"checked"}`, status), 7, "ticket:write"))
		if got.Status != status {
			t.Fatalf("status=%s want=%s", got.Status, status)
		}
	}
	n := rows(t, st, &model.TicketEvent{})
	ticketResponse(t, request(t, r, "POST", path+"/status", `{"status":"open"}`, 7, "ticket:write"))
	ticketResponse(t, request(t, r, "POST", path+"/assign", `{"assignee_user_id":20}`, 7, "ticket:write"))
	if rows(t, st, &model.TicketEvent{}) != n || len(jobs(t, st)) != 1 {
		t.Fatal("same status/assignee created extra effects")
	}
	if rows(t, st, &testAuditLog{}) == 0 {
		t.Fatal("audit plugin was not exercised")
	}
	if w := request(t, r, "GET", path, "", 7, "ticket:read"); w.Code != 200 {
		t.Fatalf("detail: %s", w.Body)
	}
}

func TestTicketWritesRejectInvalidAndCrossTenantRequests(t *testing.T) {
	st, r := apiFixture(t)
	tk := createAPI(t, r)
	path := fmt.Sprintf("/api/v1/ticket/tickets/%d", tk.ID)
	tests := []struct {
		method, path, body string
		tenant             uint64
		perm               string
		code               int
	}{
		{"PUT", path, `{"title":""}`, 7, "ticket:write", 400},
		{"PUT", path, `{"priority":"bad"}`, 7, "ticket:write", 400},
		{"PUT", path, `{"due_at":"bad"}`, 7, "ticket:write", 400},
		{"PUT", path, `{`, 7, "ticket:write", 400},
		{"POST", path + "/status", `{"status":"bad"}`, 7, "ticket:write", 400},
		{"POST", path + "/status", `{}`, 7, "ticket:write", 400},
		{"POST", path + "/assign", `{`, 7, "ticket:write", 400},
		{"PUT", "/api/v1/ticket/tickets/0", `{}`, 7, "ticket:write", 400},
		{"PUT", path, `{"title":"foreign"}`, 8, "ticket:write", 404},
		{"POST", path + "/status", `{"status":"closed"}`, 8, "ticket:write", 404},
		{"POST", path + "/assign", `{"assignee_user_id":99}`, 8, "ticket:write", 404},
		{"POST", path + "/comments", `{"content":"foreign"}`, 8, "ticket:write", 404},
		{"GET", path, ``, 8, "ticket:read", 404},
		{"GET", path + "/events", ``, 8, "ticket:read", 404},
		{"PUT", path, `{"title":"denied"}`, 7, "ticket:read", 403},
		{"POST", path + "/assign", `{"assignee_user_id":20}`, 0, "", 401},
	}
	for i, tc := range tests {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			before := rows(t, st, &model.TicketEvent{})
			w := request(t, r, tc.method, tc.path, tc.body, tc.tenant, tc.perm)
			if w.Code != tc.code {
				t.Fatalf("code=%d want=%d body=%s", w.Code, tc.code, w.Body)
			}
			got, err := st.GetTicket(tk.ID, 7)
			if err != nil || got.Title != "original" || got.AssigneeUserID != 10 || got.Status != "open" || rows(t, st, &model.TicketEvent{}) != before || len(jobs(t, st)) != 0 {
				t.Fatalf("rejected request mutated state: %+v %v", got, err)
			}
		})
	}
	if _, err := st.ChangeStatus(context.Background(), tk.ID, 7, 10, "resolved", ""); err != nil {
		t.Fatal(err)
	}
	w := request(t, r, "POST", path+"/status", `{"status":"open"}`, 7, "ticket:write")
	if w.Code != 400 {
		t.Fatalf("illegal resolved->open: %s", w.Body)
	}
}

func TestNotificationEnqueueFailureRollsBackWrites(t *testing.T) {
	for _, operation := range []string{"create", "assign", "comment"} {
		t.Run(operation, func(t *testing.T) {
			st, r := apiFixture(t)
			tk := createAPI(t, r)
			if _, err := st.Assign(context.Background(), tk.ID, 7, 10, 20); err != nil {
				t.Fatal(err)
			}
			beforeTickets, beforeEvents, beforeAudit, beforeJobs := rows(t, st, &model.Ticket{}), rows(t, st, &model.TicketEvent{}), rows(t, st, &testAuditLog{}), rows(t, st, &model.NotificationJob{})
			injected := errors.New("injected outbox failure")
			if err := st.DB().Callback().Create().Before("gorm:create").Register("test:reject_notification", func(tx *gorm.DB) {
				if tx.Statement.Table == "ticket_notification_jobs" {
					tx.AddError(injected)
				}
			}); err != nil {
				t.Fatal(err)
			}
			path := fmt.Sprintf("/api/v1/ticket/tickets/%d", tk.ID)
			body := `{"assignee_user_id":30}`
			switch operation {
			case "create":
				path = "/api/v1/ticket/tickets"
				body = `{"title":"must rollback","assignee_user_id":30}`
			case "assign":
				path += "/assign"
			case "comment":
				path += "/comments"
				body = `{"content":"must rollback"}`
			}
			w := request(t, r, "POST", path, body, 7, "ticket:write")
			if w.Code == 200 {
				t.Fatalf("write falsely succeeded despite lost notification: %s", w.Body)
			}
			got, err := st.GetTicket(tk.ID, 7)
			if err != nil || got.AssigneeUserID != 20 {
				t.Fatalf("assignment did not roll back: %+v %v", got, err)
			}
			if rows(t, st, &model.Ticket{}) != beforeTickets || rows(t, st, &model.TicketEvent{}) != beforeEvents || rows(t, st, &testAuditLog{}) != beforeAudit || rows(t, st, &model.NotificationJob{}) != beforeJobs {
				t.Fatal("partial ticket/event/audit/outbox commit")
			}
		})
	}
}

func TestCreatedAssignmentAndCommentsUseEventIdentity(t *testing.T) {
	st, r := apiFixture(t)
	tk := ticketResponse(t, request(t, r, "POST", "/api/v1/ticket/tickets", `{"title":"assigned at creation","assignee_user_id":20}`, 7, "ticket:write"))
	path := fmt.Sprintf("/api/v1/ticket/tickets/%d", tk.ID)
	createdEvents, err := st.ListEvents(tk.ID, 7)
	if err != nil {
		t.Fatal(err)
	}
	createdJobs := jobs(t, st)
	if len(createdJobs) != 1 || len(createdEvents) != 1 || createdEvents[0].Kind != model.EventCreated || createdJobs[0].UserID != 20 || createdJobs[0].RefType != "ticket_assignment" || createdJobs[0].RefID != fmt.Sprint(createdEvents[0].ID) {
		t.Fatalf("wrong creation assignment: jobs=%+v events=%+v", createdJobs, createdEvents)
	}
	body, err := json.Marshal(map[string]string{"content": " " + strings.Repeat("工", 100) + " "})
	if err != nil {
		t.Fatal(err)
	}
	w := request(t, r, "POST", path+"/comments", string(body), 7, "ticket:write")
	if w.Code != 200 {
		t.Fatalf("comment failed: %s", w.Body)
	}
	var reply struct {
		Data model.TicketEvent `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &reply); err != nil {
		t.Fatal(err)
	}
	pending := jobs(t, st)
	if len(pending) != 2 || reply.Data.ByUserID != 10 || reply.Data.TenantID != 7 || reply.Data.Content != strings.Repeat("工", 100) {
		t.Fatalf("comment=%+v jobs=%+v", reply, pending)
	}
	job := pending[1]
	var vars map[string]string
	if err := json.Unmarshal(job.VarsJSON, &vars); err != nil {
		t.Fatal(err)
	}
	if job.UserID != 20 || job.TemplateCode != "ticket.comment" || job.RefType != "ticket_comment" || job.RefID != fmt.Sprint(reply.Data.ID) || vars["snippet"] != strings.Repeat("工", 80)+"…" || vars["ticket_id"] != fmt.Sprint(tk.ID) {
		t.Fatalf("wrong comment notification: %+v vars=%+v", job, vars)
	}
	for _, uid := range []int{0, 10} {
		ticketResponse(t, request(t, r, "POST", path+"/assign", fmt.Sprintf(`{"assignee_user_id":%d}`, uid), 7, "ticket:write"))
		w = request(t, r, "POST", path+"/comments", `{"content":"no notification"}`, 7, "ticket:write")
		if w.Code != 200 || len(jobs(t, st)) != 2 {
			t.Fatalf("unassigned/self comment created notification: %s", w.Body)
		}
	}
}

func TestAssignmentNotificationsArePerEventNotPerRecipient(t *testing.T) {
	st, r := apiFixture(t)
	tk := createAPI(t, r)
	path := fmt.Sprintf("/api/v1/ticket/tickets/%d/assign", tk.ID)
	for _, uid := range []int{20, 30, 20} {
		ticketResponse(t, request(t, r, "POST", path, fmt.Sprintf(`{"assignee_user_id":%d}`, uid), 7, "ticket:write"))
	}
	pending := jobs(t, st)
	if len(pending) != 3 {
		t.Fatalf("reassignment to same recipient lost: jobs=%d want=3", len(pending))
	}
	events, err := st.ListEvents(tk.ID, 7)
	if err != nil {
		t.Fatal(err)
	}
	assignmentRefs := map[string]bool{}
	for _, event := range events {
		if event.Kind == model.EventAssign {
			assignmentRefs[fmt.Sprint(event.ID)] = true
		}
	}
	refs := map[string]bool{}
	for i, j := range pending {
		if refs[j.RefID] || !assignmentRefs[j.RefID] || j.RefType != "ticket_assignment" || j.UserID != []uint64{20, 30, 20}[i] || j.TenantID != 7 || j.TemplateCode != "ticket.assigned" {
			t.Fatalf("wrong notification identity: %+v", j)
		}
		refs[j.RefID] = true
		var vars map[string]string
		if err := json.Unmarshal(j.VarsJSON, &vars); err != nil || vars["ticket_id"] != fmt.Sprint(tk.ID) {
			t.Fatalf("wrong ticket link: %+v %v", vars, err)
		}
	}
	// Simulate successful delivery. Retrying the same assign must not create a
	// new job after the original dedupe row has gone.
	if err := st.DB().Where("tenant_id = ?", 7).Delete(&model.NotificationJob{}).Error; err != nil {
		t.Fatal(err)
	}
	ticketResponse(t, request(t, r, "POST", path, `{"assignee_user_id":20}`, 7, "ticket:write"))
	if len(jobs(t, st)) != 0 {
		t.Fatal("no-op assignment re-enqueued after delivery")
	}
}
