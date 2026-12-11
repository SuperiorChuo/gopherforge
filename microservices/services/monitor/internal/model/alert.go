package localmodel

import (
	"database/sql/driver"
	"encoding/json"
	"errors"
	"time"
)

// NotifyChannelList is the set of alert notification channels a rule opts
// into. Stored as a JSON-array TEXT column, but serializes to/from a []string
// so the API and frontend see a plain array. Empty means "use every channel
// that is configured".
type NotifyChannelList []string

func (l NotifyChannelList) Value() (driver.Value, error) {
	return json.Marshal([]string(l))
}

func (l *NotifyChannelList) Scan(value any) error {
	if value == nil {
		*l = NotifyChannelList{}
		return nil
	}
	raw, ok := value.([]byte)
	if !ok {
		if s, ok := value.(string); ok {
			raw = []byte(s)
		} else {
			return errors.New("NotifyChannelList scan: unexpected value type")
		}
	}
	return json.Unmarshal(raw, (*[]string)(l))
}

func (l NotifyChannelList) MarshalJSON() ([]byte, error) {
	return json.Marshal([]string(l))
}

func (l *NotifyChannelList) UnmarshalJSON(b []byte) error {
	return json.Unmarshal(b, (*[]string)(l))
}

// MonitorAlertRule stores an alert condition and its durable evaluation state.
type MonitorAlertRule struct {
	ID              uint              `gorm:"primaryKey" json:"id"`
	Name            string            `gorm:"size:100;not null;uniqueIndex" json:"name"`
	Metric          string            `gorm:"size:80;not null;index" json:"metric"`
	Target          string            `gorm:"size:160;not null;default:''" json:"target"`
	MinRequests     int               `gorm:"not null;default:0" json:"min_requests"`
	Operator        string            `gorm:"size:8;not null" json:"operator"`
	Threshold       float64           `gorm:"not null" json:"threshold"`
	DurationSeconds int64             `gorm:"not null;default:0" json:"duration_seconds"`
	Severity        string            `gorm:"size:16;not null;default:warning;index" json:"severity"`
	Enabled         bool              `gorm:"not null;default:true;index" json:"enabled"`
	NotifyOnResolve bool              `gorm:"not null;default:true" json:"notify_on_resolve"`
	NotifyChannels  NotifyChannelList `gorm:"type:text;not null;default:'[]'" json:"notify_channels"`
	SilenceUntil    *time.Time        `json:"silence_until"`
	State           string            `gorm:"size:16;not null;default:ok;index" json:"state"`
	PendingSince    *time.Time        `json:"pending_since"`
	FiringSince     *time.Time        `json:"firing_since"`
	LastValue       *float64          `json:"last_value"`
	LastEvaluatedAt *time.Time        `json:"last_evaluated_at"`
	LastError       string            `gorm:"size:1000;not null;default:''" json:"last_error"`
	CreatedAt       time.Time         `json:"created_at"`
	UpdatedAt       time.Time         `json:"updated_at"`
}

func (MonitorAlertRule) TableName() string {
	return "monitor_alert_rules"
}

// MonitorAlertEvent is an immutable firing or resolved transition. Notification
// delivery metadata is updated after the state transaction commits.
type MonitorAlertEvent struct {
	ID                uint64            `gorm:"primaryKey" json:"id"`
	RuleID            *uint             `gorm:"index" json:"rule_id"`
	DetachedRuleID    *uint             `gorm:"->" json:"-"`
	RuleName          string            `gorm:"size:100;not null" json:"rule_name"`
	Metric            string            `gorm:"size:80;not null;index" json:"metric"`
	Target            string            `gorm:"size:160;not null;default:''" json:"target"`
	NotifyChannels    NotifyChannelList `gorm:"type:text;not null;default:'[]'" json:"notify_channels"`
	DeliveredChannels NotifyChannelList `gorm:"type:text;not null;default:'[]'" json:"delivered_channels"`
	NotifyAttempts    int               `gorm:"not null;default:0" json:"notify_attempts"`
	NextNotifyAt      *time.Time        `gorm:"index" json:"next_notify_at"`
	NotifyLeaseToken  string            `gorm:"size:36;not null;default:''" json:"-"`
	NotifyLeaseUntil  *time.Time        `json:"-"`
	Severity          string            `gorm:"size:16;not null;index" json:"severity"`
	Status            string            `gorm:"size:16;not null;index" json:"status"`
	Value             float64           `gorm:"not null" json:"value"`
	Threshold         float64           `gorm:"not null" json:"threshold"`
	Message           string            `gorm:"size:1000;not null" json:"message"`
	NotifyStatus string     `gorm:"size:16;not null;default:pending;index" json:"notify_status"`
	NotifyError  string     `gorm:"size:1000;not null;default:''" json:"notify_error"`
	NotifiedAt   *time.Time `json:"notified_at"`
	AckStatus    string     `gorm:"size:16;not null;default:unacked;index" json:"ack_status"`
	AckBy        uint64     `gorm:"not null;default:0" json:"ack_by"`
	AckByName    string     `gorm:"size:64;not null;default:''" json:"ack_by_name"`
	AckAt        *time.Time `json:"ack_at"`
	AckNote      string     `gorm:"type:text;not null;default:''" json:"ack_note"`
	CreatedAt    time.Time  `gorm:"index" json:"created_at"`
}

func (MonitorAlertEvent) TableName() string {
	return "monitor_alert_events"
}

type MonitorAlertSummary struct {
	Total         int64     `json:"total"`
	Enabled       int64     `json:"enabled"`
	Firing        int64     `json:"firing"`
	Pending       int64     `json:"pending"`
	Error         int64     `json:"error"`
	NoData        int64     `json:"no_data"`
	UnackedFiring int64     `json:"unacked_firing"`
	CheckedAt     time.Time `json:"checked_at"`
}

// MonitorAlertSilence stores a scheduled global maintenance silence window.
type MonitorAlertSilence struct {
	ID            uint      `gorm:"primaryKey" json:"id"`
	Name          string    `gorm:"size:120;not null" json:"name"`
	MetricPattern string    `gorm:"size:120;not null;default:''" json:"metric_pattern"`
	TargetPattern string    `gorm:"size:160;not null;default:''" json:"target_pattern"`
	Severity      string    `gorm:"size:16;not null;default:''" json:"severity"`
	StartsAt      time.Time `gorm:"not null;index" json:"starts_at"`
	EndsAt        time.Time `gorm:"not null;index" json:"ends_at"`
	Comment       string    `gorm:"size:500;not null;default:''" json:"comment"`
	Enabled       bool      `gorm:"not null;default:true;index" json:"enabled"`
	CreatedBy     uint64    `gorm:"not null;default:0" json:"created_by"`
	CreatedByName string    `gorm:"size:64;not null;default:''" json:"created_by_name"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

func (MonitorAlertSilence) TableName() string {
	return "monitor_alert_silences"
}
