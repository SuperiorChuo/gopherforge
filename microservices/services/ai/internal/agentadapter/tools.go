package agentadapter

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-admin-kit/services/ai/internal/agentcore"
	"github.com/go-admin-kit/services/shared/pkg/tenant"
)

// KnowledgeDocumentSummary is the bounded projection returned by kb_list_documents.
type KnowledgeDocumentSummary struct {
	ID         uint      `json:"id"`
	Title      string    `json:"title"`
	ChunkCount int       `json:"chunk_count"`
	UpdatedAt  time.Time `json:"updated_at"`
}

// KnowledgeDocumentDetail is the read-only document returned by KnowledgeGetDocumentFunc.
type KnowledgeDocumentDetail struct {
	ID         uint      `json:"id"`
	Title      string    `json:"title"`
	Content    string    `json:"content"`
	ChunkCount int       `json:"chunk_count"`
	UpdatedAt  time.Time `json:"updated_at"`
}

// TenantUsageSummary is the bounded AI usage projection returned by ai_usage_summary.
type TenantUsageSummary struct {
	TotalRequests   int     `json:"total_requests"`
	SuccessRequests int     `json:"success_requests"`
	TotalTokens     int     `json:"total_tokens"`
	TotalCost       float64 `json:"total_cost"`
}

// KnowledgeDocumentSaveResult is returned by kb_save_document after approval.
type KnowledgeDocumentSaveResult struct {
	ID         uint `json:"id"`
	ChunkCount int  `json:"chunk_count"`
}

type KnowledgeListDocumentsFunc func(ctx context.Context, page, pageSize int) ([]KnowledgeDocumentSummary, int64, error)
type KnowledgeGetDocumentFunc func(ctx context.Context, documentID uint) (*KnowledgeDocumentDetail, error)
type KnowledgeSaveDocumentFunc func(ctx context.Context, title, content string, uploaderID uint) (*KnowledgeDocumentSaveResult, error)
type AIUsageSummaryFunc func(ctx context.Context, startTime, endTime time.Time, tenantID uint64) (*TenantUsageSummary, error)

func decodeStrictToolArgs(arguments agentcore.JSONValue, toolName string, target any) error {
	if len(bytes.TrimSpace(arguments)) == 0 {
		return agentcore.NewRecoverableToolError("invalid_arguments", fmt.Sprintf("invalid %s arguments: empty payload", toolName))
	}
	decoder := json.NewDecoder(bytes.NewReader(arguments))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return agentcore.NewRecoverableToolError("invalid_arguments", fmt.Sprintf("invalid %s arguments: %v", toolName, err))
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		if err == nil {
			return agentcore.NewRecoverableToolError("invalid_arguments", fmt.Sprintf("invalid %s arguments: multiple JSON values", toolName))
		}
		return agentcore.NewRecoverableToolError("invalid_arguments", fmt.Sprintf("invalid %s arguments: %v", toolName, err))
	}
	return nil
}

type kbListDocumentsInput struct {
	Page     int `json:"page,omitempty"`
	PageSize int `json:"page_size,omitempty"`
}

// RegisterKnowledgeListDocuments registers a tenant-scoped read-only tool that
// lists knowledge-base document titles and metadata so an agent can discover
// documents before reading or searching them.
func RegisterKnowledgeListDocuments(registry *agentcore.ToolRegistry, list KnowledgeListDocumentsFunc) error {
	if registry == nil || list == nil {
		return fmt.Errorf("kb_list_documents adapter is not configured")
	}
	return registry.Register(agentcore.ToolDefinition{
		Schema:      agentcore.ToolSpecSchema,
		Name:        "kb_list_documents",
		Description: "列出当前租户知识库中的文档清单（ID、标题、分块数与更新时间）",
		ReadOnly:    true,
		TimeoutMS:   10_000,
		InputSchema: agentcore.MustJSONValue(map[string]any{
			"type":                 "object",
			"additionalProperties": false,
			"properties": map[string]any{
				"page":      map[string]any{"type": "integer", "minimum": 1, "maximum": 100},
				"page_size": map[string]any{"type": "integer", "minimum": 1, "maximum": 50},
			},
		}),
	}, func(ctx context.Context, arguments agentcore.JSONValue) (agentcore.JSONValue, error) {
		if _, err := tenant.Require(ctx); err != nil {
			return nil, fmt.Errorf("kb_list_documents requires tenant context")
		}
		var input kbListDocumentsInput
		if err := decodeStrictToolArgs(arguments, "kb_list_documents", &input); err != nil {
			return nil, err
		}
		if input.Page == 0 {
			input.Page = 1
		}
		if input.PageSize == 0 {
			input.PageSize = 20
		}
		if input.Page < 1 || input.Page > 100 || input.PageSize < 1 || input.PageSize > 50 {
			return nil, agentcore.NewRecoverableToolError("invalid_arguments", "invalid kb_list_documents arguments: page in 1..100 and page_size in 1..50")
		}
		docs, total, err := list(ctx, input.Page, input.PageSize)
		if err != nil {
			return nil, err
		}
		if docs == nil {
			docs = []KnowledgeDocumentSummary{}
		}
		return agentcore.NewJSONValue(map[string]any{
			"documents": docs,
			"total":     total,
			"page":      input.Page,
			"page_size": input.PageSize,
		})
	})
}

type kbGetDocumentInput struct {
	DocumentID uint `json:"document_id"`
	Offset     int  `json:"offset,omitempty"`
	MaxChars   int  `json:"max_chars,omitempty"`
}

// RegisterKnowledgeGetDocument registers a tenant-scoped read-only tool that
// reads a bounded UTF-8 rune slice of one knowledge-base document by ID.
func RegisterKnowledgeGetDocument(registry *agentcore.ToolRegistry, getDoc KnowledgeGetDocumentFunc) error {
	if registry == nil || getDoc == nil {
		return fmt.Errorf("kb_get_document adapter is not configured")
	}
	return registry.Register(agentcore.ToolDefinition{
		Schema:      agentcore.ToolSpecSchema,
		Name:        "kb_get_document",
		Description: "按文档 ID 读取当前租户知识库文档的正文内容（支持按字符偏移分段读取）",
		ReadOnly:    true,
		TimeoutMS:   10_000,
		InputSchema: agentcore.MustJSONValue(map[string]any{
			"type":                 "object",
			"additionalProperties": false,
			"required":             []string{"document_id"},
			"properties": map[string]any{
				"document_id": map[string]any{"type": "integer", "minimum": 1},
				"offset":      map[string]any{"type": "integer", "minimum": 0, "maximum": 500000},
				"max_chars":   map[string]any{"type": "integer", "minimum": 100, "maximum": 12000},
			},
		}),
	}, func(ctx context.Context, arguments agentcore.JSONValue) (agentcore.JSONValue, error) {
		if _, err := tenant.Require(ctx); err != nil {
			return nil, fmt.Errorf("kb_get_document requires tenant context")
		}
		var input kbGetDocumentInput
		if err := decodeStrictToolArgs(arguments, "kb_get_document", &input); err != nil {
			return nil, err
		}
		if input.MaxChars == 0 {
			input.MaxChars = 6000
		}
		if input.DocumentID == 0 || input.Offset < 0 || input.Offset > 500_000 || input.MaxChars < 100 || input.MaxChars > 12_000 {
			return nil, agentcore.NewRecoverableToolError("invalid_arguments", "invalid kb_get_document arguments")
		}
		doc, err := getDoc(ctx, input.DocumentID)
		if err != nil {
			return nil, agentcore.NewRecoverableToolError("document_read_failed", "failed to read knowledge document")
		}
		if doc == nil {
			return nil, agentcore.NewRecoverableToolError("document_not_found", fmt.Sprintf("document_id %d not found", input.DocumentID))
		}
		runes := []rune(doc.Content)
		totalChars := len(runes)
		start := input.Offset
		if start > totalChars {
			start = totalChars
		}
		end := start + input.MaxChars
		if end > totalChars {
			end = totalChars
		}
		slice := string(runes[start:end])
		return agentcore.NewJSONValue(map[string]any{
			"id":             doc.ID,
			"title":          doc.Title,
			"chunk_count":    doc.ChunkCount,
			"total_chars":    totalChars,
			"offset":         start,
			"returned_chars": end - start,
			"has_more":       end < totalChars,
			"content":        slice,
			"updated_at":     doc.UpdatedAt,
		})
	})
}

type aiUsageSummaryInput struct {
	Days int `json:"days,omitempty"`
}

// RegisterAIUsageSummary registers a tenant-scoped read-only tool that reports
// the current tenant's AI call volume, token usage, and cost over the last N days.
func RegisterAIUsageSummary(registry *agentcore.ToolRegistry, getSummary AIUsageSummaryFunc, now func() time.Time) error {
	if registry == nil || getSummary == nil {
		return fmt.Errorf("ai_usage_summary adapter is not configured")
	}
	if now == nil {
		now = time.Now
	}
	return registry.Register(agentcore.ToolDefinition{
		Schema:      agentcore.ToolSpecSchema,
		Name:        "ai_usage_summary",
		Description: "查询当前租户近 N 天内的 AI 调用次数、Token 消耗与费用汇总",
		ReadOnly:    true,
		TimeoutMS:   10_000,
		InputSchema: agentcore.MustJSONValue(map[string]any{
			"type":                 "object",
			"additionalProperties": false,
			"properties": map[string]any{
				"days": map[string]any{"type": "integer", "minimum": 1, "maximum": 90},
			},
		}),
	}, func(ctx context.Context, arguments agentcore.JSONValue) (agentcore.JSONValue, error) {
		tenantID, err := tenant.Require(ctx)
		if err != nil {
			return nil, fmt.Errorf("ai_usage_summary requires tenant context")
		}
		var input aiUsageSummaryInput
		if err := decodeStrictToolArgs(arguments, "ai_usage_summary", &input); err != nil {
			return nil, err
		}
		if input.Days == 0 {
			input.Days = 7
		}
		if input.Days < 1 || input.Days > 90 {
			return nil, agentcore.NewRecoverableToolError("invalid_arguments", "invalid ai_usage_summary arguments: days must be 1..90")
		}
		endTime := now().UTC()
		startTime := endTime.AddDate(0, 0, -input.Days)
		summary, err := getSummary(ctx, startTime, endTime, uint64(tenantID))
		if err != nil {
			return nil, err
		}
		if summary == nil {
			summary = &TenantUsageSummary{}
		}
		failedRequests := summary.TotalRequests - summary.SuccessRequests
		if failedRequests < 0 {
			failedRequests = 0
		}
		return agentcore.NewJSONValue(map[string]any{
			"days":             input.Days,
			"start_time":       startTime.Format(time.RFC3339),
			"end_time":         endTime.Format(time.RFC3339),
			"total_requests":   summary.TotalRequests,
			"success_requests": summary.SuccessRequests,
			"failed_requests":  failedRequests,
			"total_tokens":     summary.TotalTokens,
			"total_cost":       math.Round(summary.TotalCost*1_000_000) / 1_000_000,
		})
	})
}

type currentTimeInput struct {
	Timezone string `json:"timezone,omitempty"`
}

// RegisterCurrentTime registers a deterministic read-only clock tool supporting
// any valid IANA timezone (defaulting to Asia/Shanghai, with UTC fallback if
// tzdata is unavailable).
func RegisterCurrentTime(registry *agentcore.ToolRegistry, now func() time.Time) error {
	if registry == nil {
		return fmt.Errorf("current_time adapter is not configured")
	}
	if now == nil {
		now = time.Now
	}
	return registry.Register(agentcore.ToolDefinition{
		Schema:      agentcore.ToolSpecSchema,
		Name:        "current_time",
		Description: "获取当前精确时间、日期、星期与 Unix 时间戳，支持指定 IANA 时区",
		ReadOnly:    true,
		TimeoutMS:   5_000,
		InputSchema: agentcore.MustJSONValue(map[string]any{
			"type":                 "object",
			"additionalProperties": false,
			"properties": map[string]any{
				"timezone": map[string]any{"type": "string", "minLength": 1, "maxLength": 64},
			},
		}),
	}, func(ctx context.Context, arguments agentcore.JSONValue) (agentcore.JSONValue, error) {
		var input currentTimeInput
		if err := decodeStrictToolArgs(arguments, "current_time", &input); err != nil {
			return nil, err
		}
		tz := strings.TrimSpace(input.Timezone)
		if tz == "" {
			tz = "Asia/Shanghai"
		}
		if utf8.RuneCountInString(tz) > 64 {
			return nil, agentcore.NewRecoverableToolError("invalid_timezone", "timezone exceeds 64 characters")
		}
		loc, err := time.LoadLocation(tz)
		if err != nil {
			if tz == "Asia/Shanghai" && input.Timezone == "" {
				loc = time.FixedZone("Asia/Shanghai", 8*3600)
			} else {
				return nil, agentcore.NewRecoverableToolError("unknown_timezone", fmt.Sprintf("unknown IANA timezone %q", tz))
			}
		}
		t := now().In(loc)
		return agentcore.NewJSONValue(map[string]any{
			"timezone": tz,
			"rfc3339":  t.Format(time.RFC3339),
			"date":     t.Format("2006-01-02"),
			"time":     t.Format("15:04:05"),
			"weekday":  t.Weekday().String(),
			"unix":     t.Unix(),
		})
	})
}

type calculateInput struct {
	Expression string `json:"expression"`
	Precision  *int   `json:"precision,omitempty"`
}

// RegisterCalculator registers a safe pure-Go arithmetic and aggregation tool
// so agents avoid floating-point or multi-step math hallucinations.
func RegisterCalculator(registry *agentcore.ToolRegistry) error {
	if registry == nil {
		return fmt.Errorf("calculate adapter is not configured")
	}
	return registry.Register(agentcore.ToolDefinition{
		Schema:      agentcore.ToolSpecSchema,
		Name:        "calculate",
		Description: "精确计算四则运算、括号、幂与常用汇总函数（支持 + - * / % ^ 及 abs/round/floor/ceil/sqrt/min/max/sum/avg）",
		ReadOnly:    true,
		TimeoutMS:   5_000,
		InputSchema: agentcore.MustJSONValue(map[string]any{
			"type":                 "object",
			"additionalProperties": false,
			"required":             []string{"expression"},
			"properties": map[string]any{
				"expression": map[string]any{"type": "string", "minLength": 1, "maxLength": 512},
				"precision":  map[string]any{"type": "integer", "minimum": 0, "maximum": 12},
			},
		}),
	}, func(ctx context.Context, arguments agentcore.JSONValue) (agentcore.JSONValue, error) {
		var input calculateInput
		if err := decodeStrictToolArgs(arguments, "calculate", &input); err != nil {
			return nil, err
		}
		expr := strings.TrimSpace(input.Expression)
		if expr == "" || len(expr) > maxCalcExprBytes {
			return nil, agentcore.NewRecoverableToolError("invalid_expression", "expression must be non-empty and <= 512 bytes")
		}
		if input.Precision != nil && (*input.Precision < 0 || *input.Precision > 12) {
			return nil, agentcore.NewRecoverableToolError("invalid_precision", "precision must be 0..12")
		}
		val, err := evaluateMathExpression(expr)
		if err != nil {
			return nil, agentcore.NewRecoverableToolError("invalid_expression", err.Error())
		}
		var formatted string
		if input.Precision != nil {
			factor := math.Pow(10, float64(*input.Precision))
			val = math.Round(val*factor) / factor
			if val == 0 {
				val = 0
			}
			formatted = strconv.FormatFloat(val, 'f', *input.Precision, 64)
		} else {
			formatted = strconv.FormatFloat(val, 'f', -1, 64)
		}
		return agentcore.NewJSONValue(map[string]any{
			"expression": expr,
			"result":     val,
			"formatted":  formatted,
		})
	})
}

type kbSaveDocumentInput struct {
	Title   string `json:"title"`
	Content string `json:"content"`
}

// RegisterKnowledgeSaveDocument registers an approval-gated mutating tool that
// saves a new document into the current tenant's knowledge base after human sign-off.
func RegisterKnowledgeSaveDocument(registry *agentcore.ToolRegistry, saveDoc KnowledgeSaveDocumentFunc) error {
	if registry == nil || saveDoc == nil {
		return fmt.Errorf("kb_save_document adapter is not configured")
	}
	return registry.Register(agentcore.ToolDefinition{
		Schema:           agentcore.ToolSpecSchema,
		Name:             "kb_save_document",
		Description:      "【需人工审批】将归纳或生成的文档保存到当前租户知识库并建立检索索引",
		ReadOnly:         false,
		RequiresApproval: true,
		TimeoutMS:        30_000,
		InputSchema: agentcore.MustJSONValue(map[string]any{
			"type":                 "object",
			"additionalProperties": false,
			"required":             []string{"title", "content"},
			"properties": map[string]any{
				"title":   map[string]any{"type": "string", "minLength": 1, "maxLength": 200},
				"content": map[string]any{"type": "string", "minLength": 1, "maxLength": 50000},
			},
		}),
	}, func(ctx context.Context, arguments agentcore.JSONValue) (agentcore.JSONValue, error) {
		if _, err := tenant.Require(ctx); err != nil {
			return nil, fmt.Errorf("kb_save_document requires tenant context")
		}
		var input kbSaveDocumentInput
		if err := decodeStrictToolArgs(arguments, "kb_save_document", &input); err != nil {
			return nil, err
		}
		title := strings.TrimSpace(input.Title)
		content := strings.TrimSpace(input.Content)
		if title == "" || utf8.RuneCountInString(title) > 200 || content == "" || utf8.RuneCountInString(content) > 50_000 {
			return nil, agentcore.NewRecoverableToolError("invalid_arguments", "title must be 1..200 chars and content 1..50000 chars")
		}
		var uploaderID uint
		if meta, ok := agentcore.ToolExecutionMetaFromContext(ctx); ok {
			uploaderID = uint(meta.ActorID)
		}
		saved, err := saveDoc(ctx, title, content, uploaderID)
		if err != nil {
			return nil, agentcore.NewRecoverableToolError("kb_save_failed", "failed to save knowledge document")
		}
		if saved == nil {
			return nil, fmt.Errorf("kb_save_document returned nil result")
		}
		return agentcore.NewJSONValue(map[string]any{
			"saved":       true,
			"document_id": saved.ID,
			"title":       title,
			"chunk_count": saved.ChunkCount,
		})
	})
}
