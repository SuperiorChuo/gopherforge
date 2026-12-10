// Package model defines the ticket M1 entities: work orders linked to IM
// conversations / CRM customers, with a minimal status machine and event log.
package model

import "time"

// Status values.
const (
	StatusOpen       = "open"
	StatusInProgress = "in_progress"
	StatusResolved   = "resolved"
	StatusClosed     = "closed"
)

// Priority values.
const (
	PriorityLow    = "low"
	PriorityNormal = "normal"
	PriorityHigh   = "high"
	PriorityUrgent = "urgent"
)

// Source values.
const (
	SourceManual = "manual"
	SourceIM     = "im"
	SourceCall   = "call"
	SourceOther  = "other"
)

// Event kinds.
const (
	EventCreated   = "created"
	EventComment   = "comment"
	EventStatus    = "status_change"
	EventAssign    = "assign"
	EventUpdate    = "update"
	EventEscalated = "escalated"
)

// TicketAttachment describes one uploaded file attached to a ticket comment.
type TicketAttachment struct {
	Name        string `json:"name"`
	URL         string `json:"url"`
	Size        int64  `json:"size,omitempty"`
	ContentType string `json:"content_type,omitempty"`
}

// Ticket is a support work order.
type Ticket struct {
	ID       uint64 `gorm:"primaryKey" json:"id"`
	TenantID uint64 `gorm:"not null;default:1;index" json:"tenant_id"`
	// TicketNo human-readable id, unique per tenant (e.g. TK-12).
	TicketNo string `gorm:"size:32;not null;index" json:"ticket_no"`
	Title    string `gorm:"size:256;not null" json:"title"`
	// Description free text / IM summary paste.
	Description string `gorm:"type:text" json:"description,omitempty"`
	// Status: open | in_progress | resolved | closed
	Status string `gorm:"size:32;not null;default:open;index" json:"status"`
	// Priority: low | normal | high | urgent
	Priority string `gorm:"size:16;not null;default:normal;index" json:"priority"`
	// Category: optional service category (e.g. billing | technical | account | general)
	Category string `gorm:"size:64;not null;default:'';index" json:"category,omitempty"`
	// Source: manual | im | call | other
	Source string `gorm:"size:32;not null;default:manual;index" json:"source"`

	CreatorUserID  uint64 `gorm:"not null;index" json:"creator_user_id"`
	AssigneeUserID uint64 `gorm:"not null;default:0;index" json:"assignee_user_id"`

	// Optional CRM / IM links (soft references, no cross-service FK).
	CustomerID           uint64 `gorm:"not null;default:0;index" json:"customer_id,omitempty"`
	ConversationPublicID string `gorm:"size:64;index" json:"conversation_public_id,omitempty"`
	IMVisitorID          uint64 `gorm:"not null;default:0;index" json:"im_visitor_id,omitempty"`

	ContactName  string `gorm:"size:128" json:"contact_name,omitempty"`
	ContactPhone string `gorm:"size:32;index" json:"contact_phone,omitempty"`

	// DueAt optional SLA resolution deadline; overdue = now > DueAt && status open|in_progress.
	DueAt              *time.Time `json:"due_at,omitempty"`
	FirstResponseDueAt *time.Time `json:"first_response_due_at,omitempty"`
	FirstResponseAt    *time.Time `json:"first_response_at,omitempty"`
	EscalatedAt        *time.Time `json:"escalated_at,omitempty"`
	EscalatedToUserID  uint64     `gorm:"not null;default:0" json:"escalated_to_user_id,omitempty"`
	ResolvedAt         *time.Time `json:"resolved_at,omitempty"`
	ClosedAt           *time.Time `json:"closed_at,omitempty"`
	ResolveNote        string     `gorm:"type:text" json:"resolve_note,omitempty"`

	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

func (Ticket) TableName() string { return "ticket_tickets" }

// TicketEvent is an append-only timeline entry (comments + system changes).
type TicketEvent struct {
	ID       uint64 `gorm:"primaryKey" json:"id"`
	TenantID uint64 `gorm:"not null;default:1;index" json:"tenant_id"`
	TicketID uint64 `gorm:"not null;index" json:"ticket_id"`
	// Kind: created | comment | status_change | assign | update | escalated
	Kind            string    `gorm:"size:32;not null;index" json:"kind"`
	Content         string    `gorm:"type:text" json:"content,omitempty"`
	IsInternal      bool      `gorm:"not null;default:false;index" json:"is_internal"`
	AttachmentsJSON string    `gorm:"type:text;not null;default:'[]'" json:"attachments_json,omitempty"`
	FromStatus      string    `gorm:"size:32" json:"from_status,omitempty"`
	ToStatus        string    `gorm:"size:32" json:"to_status,omitempty"`
	ByUserID        uint64    `gorm:"not null;default:0;index" json:"by_user_id"`
	CreatedAt       time.Time `json:"created_at"`
}

func (TicketEvent) TableName() string { return "ticket_events" }

// TicketSLAPolicy stores per-tenant SLA targets and escalation configuration
// for each ticket priority level.
type TicketSLAPolicy struct {
	ID                uint64    `gorm:"primaryKey" json:"id"`
	TenantID          uint64    `gorm:"not null;default:1;uniqueIndex:uk_ticket_sla_tenant_priority" json:"tenant_id"`
	Priority          string    `gorm:"size:16;not null;uniqueIndex:uk_ticket_sla_tenant_priority" json:"priority"`
	FRTMinutes        int       `gorm:"not null;default:60" json:"frt_minutes"`
	ResolutionMinutes int       `gorm:"not null;default:1440" json:"resolution_minutes"`
	BusinessHoursOnly bool      `gorm:"not null;default:false" json:"business_hours_only"`
	EscalateToUserID  uint64    `gorm:"not null;default:0" json:"escalate_to_user_id"`
	Enabled           bool      `gorm:"not null" json:"enabled"`
	UpdatedAt         time.Time `json:"updated_at"`
}

func (TicketSLAPolicy) TableName() string { return "ticket_sla_policies" }

// TicketRoutingRule auto-assigns incoming unassigned tickets matching priority,
// category, source, or title/description keyword rules.
type TicketRoutingRule struct {
	ID              uint64    `gorm:"primaryKey" json:"id"`
	TenantID        uint64    `gorm:"not null;default:1;index" json:"tenant_id"`
	Name            string    `gorm:"size:120;not null" json:"name"`
	PriorityFilter  string    `gorm:"size:16;not null;default:''" json:"priority_filter"`
	CategoryFilter  string    `gorm:"size:64;not null;default:''" json:"category_filter"`
	SourceFilter    string    `gorm:"size:32;not null;default:''" json:"source_filter"`
	KeywordContains string    `gorm:"size:128;not null;default:''" json:"keyword_contains"`
	AssignUserID    uint64    `gorm:"not null" json:"assign_user_id"`
	Sort            int       `gorm:"not null;default:100" json:"sort"`
	Enabled         bool      `gorm:"not null" json:"enabled"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
}

func (TicketRoutingRule) TableName() string { return "ticket_routing_rules" }

// NotificationJob durably delivers user-facing ticket notifications.
type NotificationJob struct {
	ID           uint64    `gorm:"primaryKey"`
	TenantID     uint64    `gorm:"not null;index"`
	DedupeKey    string    `gorm:"size:160;not null;uniqueIndex"`
	UserID       uint64    `gorm:"not null"`
	TemplateCode string    `gorm:"size:64;not null"`
	RefType      string    `gorm:"size:64;not null"`
	RefID        string    `gorm:"size:96;not null"`
	VarsJSON     []byte    `gorm:"type:jsonb;not null"`
	Status       string    `gorm:"size:16;not null;default:pending;index:idx_ticket_notify_due,priority:1"`
	Attempts     int       `gorm:"not null;default:0"`
	NextAt       time.Time `gorm:"not null;index:idx_ticket_notify_due,priority:2"`
	LastError    string    `gorm:"size:512"`
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

func (NotificationJob) TableName() string { return "ticket_notification_jobs" }
