package system

import (
	"bytes"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	service "github.com/go-admin-kit/services/audit/internal/service/system"
	"github.com/go-admin-kit/services/shared/pkg/response"
)

// AuditLogAPI exposes independent business audit logs.
type AuditLogAPI struct {
	logService service.AuditLogService
}

func NewAuditLogAPI() *AuditLogAPI {
	return &AuditLogAPI{
		logService: service.AuditLogService{},
	}
}

// NewAuditLogAPIWithService creates an AuditLogAPI instance from an injected service.
func NewAuditLogAPIWithService(logService service.AuditLogService) *AuditLogAPI {
	return &AuditLogAPI{logService: logService}
}

func (a *AuditLogAPI) GetAuditLogs(c *gin.Context) {
	var req service.AuditLogListRequest
	if err := c.ShouldBindQuery(&req); err != nil {
		response.BadRequest(c, "invalid query parameters")
		return
	}

	result, err := a.logService.ListLogsContext(c.Request.Context(), req)
	if err != nil {
		internalServerError(c, "failed to list audit logs", err)
		return
	}

	response.Success(c, result)
}

// VerifyAuditChain verifies the SHA-256 tamper-evident hash chain for recent audit logs.
func (a *AuditLogAPI) VerifyAuditChain(c *gin.Context) {
	limit, _ := strconv.Atoi(c.Query("limit"))
	result, err := a.logService.VerifyChainContext(c.Request.Context(), limit)
	if err != nil {
		internalServerError(c, "failed to verify audit log hash chain", err)
		return
	}
	response.Success(c, result)
}

// SealAuditChain seals unhashed audit rows into the tamper-evident hash chain.
func (a *AuditLogAPI) SealAuditChain(c *gin.Context) {
	limit, _ := strconv.Atoi(c.Query("limit"))
	result, err := a.logService.SealChainContext(c.Request.Context(), limit)
	if err != nil {
		internalServerError(c, "failed to seal audit log hash chain", err)
		return
	}
	response.Success(c, result)
}

// ExportAuditLogs exports filtered audit rows as CSV or JSON compliance report
// with an X-Audit-Export-SHA256 integrity checksum header.
func (a *AuditLogAPI) ExportAuditLogs(c *gin.Context) {
	var req service.AuditLogListRequest
	if err := c.ShouldBindQuery(&req); err != nil {
		response.BadRequest(c, "invalid query parameters")
		return
	}

	logs, err := a.logService.ExportLogsContext(c.Request.Context(), req)
	if err != nil {
		internalServerError(c, "failed to export audit logs", err)
		return
	}

	format := strings.ToLower(strings.TrimSpace(c.DefaultQuery("format", "csv")))
	nowStamp := time.Now().Format("20060102150405")

	if format == "json" {
		payload, marshalErr := json.MarshalIndent(map[string]any{
			"exported_at": time.Now().UTC().Format(time.RFC3339),
			"count":       len(logs),
			"items":       logs,
		}, "", "  ")
		if marshalErr != nil {
			internalServerError(c, "failed to encode audit log export", marshalErr)
			return
		}
		sum := sha256.Sum256(payload)
		filename := fmt.Sprintf("audit_logs_%s.json", nowStamp)
		c.Header("Content-Type", "application/json; charset=utf-8")
		c.Header("Content-Disposition", fmt.Sprintf("attachment; filename=%s", filename))
		c.Header("X-Audit-Export-SHA256", hex.EncodeToString(sum[:]))
		c.Header("Access-Control-Expose-Headers", "X-Audit-Export-SHA256, Content-Disposition")
		_, _ = c.Writer.Write(payload)
		return
	}

	var buf bytes.Buffer
	// UTF-8 BOM so spreadsheet tools read UTF-8 headers cleanly.
	buf.WriteString("\xEF\xBB\xBF")
	writer := csv.NewWriter(&buf)
	_ = writer.Write([]string{"ID", "Actor", "Action", "TargetType", "TargetID", "Before", "After", "Summary", "EntryHash", "CreatedAt"})
	for _, log := range logs {
		before := snapshotJSON(log.BeforeJSON)
		after := snapshotJSON(log.AfterJSON)
		_ = writer.Write([]string{
			strconv.FormatUint(uint64(log.ID), 10),
			log.ActorID,
			log.Action,
			log.TargetType,
			log.TargetID,
			before,
			after,
			log.Summary,
			log.EntryHash,
			log.CreatedAt.Format("2006-01-02 15:04:05"),
		})
	}
	writer.Flush()

	payload := buf.Bytes()
	sum := sha256.Sum256(payload)
	filename := fmt.Sprintf("audit_logs_%s.csv", nowStamp)
	c.Header("Content-Type", "text/csv; charset=utf-8")
	c.Header("Content-Disposition", fmt.Sprintf("attachment; filename=%s", filename))
	c.Header("X-Audit-Export-SHA256", hex.EncodeToString(sum[:]))
	c.Header("Access-Control-Expose-Headers", "X-Audit-Export-SHA256, Content-Disposition")
	_, _ = c.Writer.Write(payload)
}

func snapshotJSON(v map[string]any) string {
	if len(v) == 0 {
		return ""
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprintf("%v", v)
	}
	return string(raw)
}
