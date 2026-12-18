package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/go-admin-kit/services/ai/internal/agentcore"
	localmodel "github.com/go-admin-kit/services/ai/internal/model"
	aisvc "github.com/go-admin-kit/services/ai/internal/service/ai"
	"github.com/go-admin-kit/services/shared/pkg/tenant"
	"github.com/go-admin-kit/services/shared/pkg/webhookx"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func setupWebhookTriggerTestRouter(t *testing.T) (*gin.Engine, *gorm.DB, *aisvc.AgentStudioService, *localmodel.AIAgentTrigger, string) {
	t.Helper()
	gin.SetMode(gin.TestMode)

	dsn := fmt.Sprintf("file:webhook-trigger-http-%d?mode=memory&cache=shared", time.Now().UnixNano())
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(
		&agentcore.AgentDefinition{},
		&agentcore.AgentVersion{},
		&agentcore.AgentVersionTool{},
		&agentcore.AgentSession{},
		&agentcore.AgentRun{},
		&agentcore.AgentStep{},
		&agentcore.AgentToolCall{},
		&agentcore.AgentToolApproval{},
		&agentcore.RunEvent{},
		&localmodel.AIAgentTrigger{},
	); err != nil {
		t.Fatalf("automigrate: %v", err)
	}

	repo := agentcore.NewRepository(db)
	agentSvc := agentcore.NewService(repo, handlerModelPort{}, agentcore.NewToolRegistry())
	studio := aisvc.NewAgentStudioService(db, agentSvc)

	const secretPrompt = "TOP_SECRET_SYSTEM_PROMPT_DO_NOT_LEAK_XYZ"
	ctx := tenant.WithContext(context.Background(), 7)
	def, err := agentSvc.CreateDefinition(ctx, 9, agentcore.CreateDefinitionInput{
		AgentKey: "webhook_sec_agent",
		Name:     "Webhook Security Agent",
	})
	if err != nil {
		t.Fatalf("create def: %v", err)
	}
	if _, err := agentSvc.PublishVersion(ctx, def.ID, 9, agentcore.PublishVersionInput{
		Instructions:   secretPrompt,
		ModelID:        1,
		Tools:          []string{},
		MaxSteps:       4,
		TimeoutSeconds: 30,
	}); err != nil {
		t.Fatalf("publish version: %v", err)
	}

	trig, err := studio.CreateTrigger(ctx, aisvc.TriggerInput{
		AgentID:       def.ID,
		Name:          "External Alert Hook",
		TriggerType:   localmodel.AgentTriggerWebhook,
		InputTemplate: "Handle alert: {{payload}}",
		CreatedBy:     9,
	})
	if err != nil {
		t.Fatalf("create trigger: %v", err)
	}

	h := NewHandler(func(context.Context) StatusInfo { return StatusInfo{} }, aisvc.ChatService{}, aisvc.KnowledgeService{}, aisvc.InsightService{})
	h.SetAgentService(agentSvc)
	h.SetAgentStudioService(studio)

	r := gin.New()
	r.POST("/webhooks/triggers/:token", h.FireAgentWebhookTrigger)
	return r, db, studio, trig, secretPrompt
}

func TestFireAgentWebhookTriggerSanitizesResponseAndEnforcesSecurity(t *testing.T) {
	r, db, _, trig, secretPrompt := setupWebhookTriggerTestRouter(t)

	// 1. Valid request: must NOT leak checkpoint or system prompt instructions.
	body := `{"alert":"disk_full"}`
	req := httptest.NewRequest(http.MethodPost, "/webhooks/triggers/"+trig.WebhookToken, strings.NewReader(body))
	req.Header.Set("Idempotency-Key", "delivery-001")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST webhook = %d body=%s", rec.Code, rec.Body.String())
	}
	rawBody := rec.Body.String()
	if strings.Contains(rawBody, secretPrompt) || strings.Contains(rawBody, "checkpoint") || strings.Contains(rawBody, "instructions") {
		t.Fatalf("webhook response leaked sensitive prompt/checkpoint: %s", rawBody)
	}
	var resp1 struct {
		Data aisvc.WebhookFireResult `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp1); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if resp1.Data.RunID == 0 || resp1.Data.Reused || resp1.Data.Status != agentcore.RunQueued {
		t.Fatalf("unexpected first webhook result: %+v", resp1.Data)
	}

	// 2. Retry with same Idempotency-Key deduplicates to the same run_id and does not increment trigger_count.
	req2 := httptest.NewRequest(http.MethodPost, "/webhooks/triggers/"+trig.WebhookToken, strings.NewReader(body))
	req2.Header.Set("Idempotency-Key", "delivery-001")
	rec2 := httptest.NewRecorder()
	r.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("retry webhook = %d body=%s", rec2.Code, rec2.Body.String())
	}
	var resp2 struct {
		Data aisvc.WebhookFireResult `json:"data"`
	}
	if err := json.Unmarshal(rec2.Body.Bytes(), &resp2); err != nil {
		t.Fatalf("decode retry response: %v", err)
	}
	if resp2.Data.RunID != resp1.Data.RunID || !resp2.Data.Reused {
		t.Fatalf("expected deduplicated run_id=%d reused=true, got %+v", resp1.Data.RunID, resp2.Data)
	}
	var reloaded localmodel.AIAgentTrigger
	if err := db.First(&reloaded, trig.ID).Error; err != nil {
		t.Fatal(err)
	}
	if reloaded.TriggerCount != 1 {
		t.Fatalf("trigger_count = %d, want 1 after idempotent retry", reloaded.TriggerCount)
	}

	// 3. Invalid HMAC signature must be rejected with 401.
	now := time.Now().UTC().Unix()
	badSigReq := httptest.NewRequest(http.MethodPost, "/webhooks/triggers/"+trig.WebhookToken, strings.NewReader(body))
	badSigReq.Header.Set("X-GopherForge-Timestamp", strconv.FormatInt(now, 10))
	badSigReq.Header.Set("X-GopherForge-Signature", "v1=deadbeef")
	badSigRec := httptest.NewRecorder()
	r.ServeHTTP(badSigRec, badSigReq)
	if badSigRec.Code != http.StatusUnauthorized {
		t.Fatalf("invalid signature status = %d, want 401 (body=%s)", badSigRec.Code, badSigRec.Body.String())
	}

	// 4. Expired HMAC timestamp (> 5min skew) must be rejected with 401.
	oldTS := time.Now().UTC().Add(-10 * time.Minute).Unix()
	staleReq := httptest.NewRequest(http.MethodPost, "/webhooks/triggers/"+trig.WebhookToken, strings.NewReader(body))
	staleReq.Header.Set("X-GopherForge-Timestamp", strconv.FormatInt(oldTS, 10))
	staleReq.Header.Set("X-GopherForge-Signature", webhookx.Signature([]byte(trig.WebhookToken), oldTS, []byte(body)))
	staleRec := httptest.NewRecorder()
	r.ServeHTTP(staleRec, staleReq)
	if staleRec.Code != http.StatusUnauthorized {
		t.Fatalf("stale signature status = %d, want 401", staleRec.Code)
	}

	// 5. Valid HMAC signature succeeds (including when AI_WEBHOOK_REQUIRE_SIGNATURE=true).
	t.Setenv("AI_WEBHOOK_REQUIRE_SIGNATURE", "true")
	unsignedReq := httptest.NewRequest(http.MethodPost, "/webhooks/triggers/"+trig.WebhookToken, strings.NewReader(body))
	unsignedRec := httptest.NewRecorder()
	r.ServeHTTP(unsignedRec, unsignedReq)
	if unsignedRec.Code != http.StatusUnauthorized {
		t.Fatalf("unsigned request with AI_WEBHOOK_REQUIRE_SIGNATURE=true status = %d, want 401", unsignedRec.Code)
	}

	signedReq := httptest.NewRequest(http.MethodPost, "/webhooks/triggers/"+trig.WebhookToken, strings.NewReader(body))
	signedReq.Header.Set("X-GopherForge-Timestamp", strconv.FormatInt(now, 10))
	signedReq.Header.Set("X-GopherForge-Signature", webhookx.Signature([]byte(trig.WebhookToken), now, []byte(body)))
	signedReq.Header.Set("Idempotency-Key", "delivery-signed-001")
	signedRec := httptest.NewRecorder()
	r.ServeHTTP(signedRec, signedReq)
	if signedRec.Code != http.StatusOK {
		t.Fatalf("valid signed request status = %d body=%s", signedRec.Code, signedRec.Body.String())
	}

	// 6. Oversized payload (> 20000 runes) returns 413 cleanly.
	t.Setenv("AI_WEBHOOK_REQUIRE_SIGNATURE", "false")
	hugeBody := strings.Repeat("a", 25_000)
	hugeReq := httptest.NewRequest(http.MethodPost, "/webhooks/triggers/"+trig.WebhookToken, strings.NewReader(hugeBody))
	hugeRec := httptest.NewRecorder()
	r.ServeHTTP(hugeRec, hugeReq)
	if hugeRec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized payload status = %d, want 413 (body=%s)", hugeRec.Code, hugeRec.Body.String())
	}

	// 7. Trigger with CreatedBy=0 must fail closed (never silently run as superadmin actor=1).
	if err := db.Model(&localmodel.AIAgentTrigger{}).Where("id = ?", trig.ID).Update("created_by", 0).Error; err != nil {
		t.Fatal(err)
	}
	orphanReq := httptest.NewRequest(http.MethodPost, "/webhooks/triggers/"+trig.WebhookToken, strings.NewReader(`{"x":1}`))
	orphanRec := httptest.NewRecorder()
	r.ServeHTTP(orphanRec, orphanReq)
	if orphanRec.Code != http.StatusBadRequest {
		t.Fatalf("ownerless trigger status = %d, want 400 (body=%s)", orphanRec.Code, orphanRec.Body.String())
	}
	if strings.Contains(orphanRec.Body.String(), "created_by") || strings.Contains(orphanRec.Body.String(), "sql") {
		t.Fatalf("error message leaked internal details: %s", orphanRec.Body.String())
	}
}
