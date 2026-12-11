package system

import (
	"context"
	"errors"
	"strings"

	"github.com/gin-gonic/gin"
	dao "github.com/go-admin-kit/services/audit/internal/dao/system"
	localmodel "github.com/go-admin-kit/services/audit/internal/model"
	"github.com/go-admin-kit/services/shared/pkg/tenant"
	"gorm.io/gorm"
)

const (
	defaultAuditActorType = "operator"
	defaultAuditActorID   = "web-console"
	defaultAuditLimit     = 200
	maxAuditPageSize      = 500
)

// AuditLogService handles independent business audit log behavior.
type AuditLogService struct {
	logDAO dao.AuditLogDAO
}

// NewAuditLogServiceWithDB builds an AuditLogService backed by an injected
// database handle.
func NewAuditLogServiceWithDB(db *gorm.DB) AuditLogService {
	return AuditLogService{logDAO: *dao.NewAuditLogDAO(db)}
}

type AuditLogListRequest struct {
	Metadata   string `form:"metadata" json:"metadata" binding:"omitempty,oneof=all facets none"`
	Page       int    `form:"page" json:"page"`
	PageSize   int    `form:"page_size" json:"page_size"`
	Limit      int    `form:"limit" json:"limit"`
	Action     string `form:"action" json:"action"`
	TargetType string `form:"target_type" json:"target_type"`
	TargetID   string `form:"target_id" json:"target_id"`
	Keyword    string `form:"keyword" json:"keyword"`
	SortBy     string `form:"sort_by" json:"sort_by"`
	SortOrder  string `form:"sort_order" json:"sort_order"`
}

type AuditRecordRequest struct {
	ActorType  string         `json:"actor_type"`
	ActorID    string         `json:"actor_id"`
	Action     string         `json:"action"`
	TargetType string         `json:"target_type"`
	TargetID   string         `json:"target_id"`
	Before     map[string]any `json:"before"`
	After      map[string]any `json:"after"`
	Summary    string         `json:"summary"`
}

func (s *AuditLogService) Record(c *gin.Context, req AuditRecordRequest) error {
	ctx := context.Background()
	if c != nil && c.Request != nil {
		ctx = c.Request.Context()
	}
	return s.RecordContext(ctx, c, req)
}

func (s *AuditLogService) RecordContext(ctx context.Context, c *gin.Context, req AuditRecordRequest) error {
	log := buildAuditLog(c, req)
	if log.Action == "" {
		return errors.New("action is required")
	}
	if log.TargetType == "" {
		return errors.New("target_type is required")
	}
	if log.TargetID == "" {
		return errors.New("target_id is required")
	}
	return s.logDAO.CreateLogContext(ctx, log)
}

func (s *AuditLogService) ListLogsContext(ctx context.Context, req AuditLogListRequest) (dao.AuditLogListResult, error) {
	normalized := NormalizeAuditLogListRequest(req)
	return s.logDAO.ListLogsContext(ctx, dao.AuditLogListQuery{
		Metadata:   normalized.Metadata,
		Page:       normalized.Page,
		PageSize:   normalized.PageSize,
		Action:     normalized.Action,
		TargetType: normalized.TargetType,
		TargetID:   normalized.TargetID,
		Keyword:    normalized.Keyword,
		SortBy:     normalized.SortBy,
		SortOrder:  normalized.SortOrder,
	})
}

// ExportLogsContext streams up to maxExportRows audit rows with the same
// filters as the list, unpaginated, for CSV or JSON compliance export.
func (s *AuditLogService) ExportLogsContext(ctx context.Context, req AuditLogListRequest) ([]localmodel.AuditLog, error) {
	normalized := NormalizeAuditLogListRequest(req)
	return s.logDAO.ExportLogsContext(ctx, dao.AuditLogListQuery{
		Action:     normalized.Action,
		TargetType: normalized.TargetType,
		TargetID:   normalized.TargetID,
		Keyword:    normalized.Keyword,
		SortBy:     normalized.SortBy,
		SortOrder:  normalized.SortOrder,
	})
}

// VerifyChainContext validates the SHA-256 tamper-evident hash chain for recent audit rows.
func (s *AuditLogService) VerifyChainContext(ctx context.Context, limit int) (dao.AuditChainVerifyResult, error) {
	return s.logDAO.VerifyChainContext(ctx, limit)
}

// SealChainContext seals legacy unhashed audit rows into the tamper-evident hash chain.
func (s *AuditLogService) SealChainContext(ctx context.Context, limit int) (dao.AuditChainSealResult, error) {
	return s.logDAO.SealChainContext(ctx, limit)
}

func NormalizeAuditLogListRequest(req AuditLogListRequest) AuditLogListRequest {
	req.Action = strings.TrimSpace(req.Action)
	req.TargetType = strings.TrimSpace(req.TargetType)
	req.TargetID = strings.TrimSpace(req.TargetID)
	req.Keyword = strings.TrimSpace(req.Keyword)
	req.SortBy = NormalizeAuditSortBy(req.SortBy)
	req.SortOrder = NormalizeAuditSortOrder(req.SortOrder)

	pageSize := req.PageSize
	if pageSize == 0 {
		pageSize = req.Limit
	}
	if pageSize == 0 {
		pageSize = defaultAuditLimit
	}
	if pageSize < 1 {
		pageSize = 1
	}
	if pageSize > maxAuditPageSize {
		pageSize = maxAuditPageSize
	}
	req.PageSize = pageSize

	if req.Page < 1 {
		req.Page = 1
	}
	return req
}

func NormalizeAuditSortBy(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "id", "action", "target_type", "target_id", "actor_id":
		return strings.ToLower(strings.TrimSpace(value))
	default:
		return "created_at"
	}
}

func NormalizeAuditSortOrder(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "asc":
		return "asc"
	case "desc":
		return "desc"
	default:
		return "desc"
	}
}

func normalizeAuditRecord(log *localmodel.AuditLog) {
	log.Action = strings.TrimSpace(log.Action)
	log.TargetType = strings.TrimSpace(log.TargetType)
	log.TargetID = strings.TrimSpace(log.TargetID)
	log.ActorType = strings.TrimSpace(log.ActorType)
	log.ActorID = strings.TrimSpace(log.ActorID)
	log.Summary = strings.TrimSpace(log.Summary)
	if log.ActorType == "" {
		log.ActorType = defaultAuditActorType
	}
	if log.ActorID == "" {
		log.ActorID = defaultAuditActorID
	}
}

func buildAuditLog(c *gin.Context, req AuditRecordRequest) *localmodel.AuditLog {
	actorType, actorID := resolveAuditActor(c)
	if value := strings.TrimSpace(req.ActorType); value != "" {
		actorType = value
	}
	if value := strings.TrimSpace(req.ActorID); value != "" {
		actorID = value
	}

	var reqCtx context.Context
	if c != nil && c.Request != nil {
		reqCtx = c.Request.Context()
	}
	log := &localmodel.AuditLog{
		TenantID:   resolveAuditTenantID(c, reqCtx),
		ActorType:  actorType,
		ActorID:    actorID,
		Action:     req.Action,
		TargetType: req.TargetType,
		TargetID:   req.TargetID,
		BeforeJSON: req.Before,
		AfterJSON:  req.After,
		Summary:    req.Summary,
	}
	normalizeAuditRecord(log)
	return log
}

func resolveAuditTenantID(c *gin.Context, ctx context.Context) uint {
	if c != nil {
		if v, ok := c.Get("tenant_id"); ok {
			switch tid := v.(type) {
			case uint:
				if tid > 0 {
					return tid
				}
			case uint64:
				if tid > 0 {
					return uint(tid)
				}
			}
		}
	}
	return tenant.FromContextOrDefault(ctx)
}

func resolveAuditActor(c *gin.Context) (string, string) {
	actorType := defaultAuditActorType
	actorID := defaultAuditActorID
	if c == nil {
		return actorType, actorID
	}
	if value, ok := c.Get("audit_actor_type"); ok {
		if typed, ok := value.(string); ok && strings.TrimSpace(typed) != "" {
			actorType = strings.TrimSpace(typed)
		}
	}
	if value, ok := c.Get("audit_actor_id"); ok {
		if typed, ok := value.(string); ok && strings.TrimSpace(typed) != "" {
			actorID = strings.TrimSpace(typed)
		}
	}
	return actorType, actorID
}
