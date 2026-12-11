package monitor

import (
	"context"
	"errors"
	"strings"
	"time"

	localmodel "github.com/go-admin-kit/services/monitor/internal/model"
)

var (
	ErrInvalidAlertAckStatus = errors.New("invalid alert ack status")
	ErrInvalidAlertSilence   = errors.New("invalid alert silence window")
)

type alertSilenceMatcher interface {
	FindMatchingSilenceContext(ctx context.Context, at time.Time, metric, target, severity string) (*localmodel.MonitorAlertSilence, error)
}

type alertGovernanceStore interface {
	AckAlertEventContext(ctx context.Context, id uint64, scope, ackStatus string, actorID uint64, actorName, ackNote string) (*localmodel.MonitorAlertEvent, error)
	SilenceRuleContext(ctx context.Context, id uint, until *time.Time) (*localmodel.MonitorAlertRule, error)
	ListSilencesContext(ctx context.Context) ([]localmodel.MonitorAlertSilence, error)
	CreateSilenceContext(ctx context.Context, silence *localmodel.MonitorAlertSilence) error
	UpdateSilenceContext(ctx context.Context, id uint, updates map[string]any) (*localmodel.MonitorAlertSilence, error)
	DeleteSilenceContext(ctx context.Context, id uint) error
}

type AlertSilenceInput struct {
	Name          string
	MetricPattern string
	TargetPattern string
	Severity      string
	StartsAt      time.Time
	EndsAt        time.Time
	Comment       string
	Enabled       bool
	CreatedBy     uint64
	CreatedByName string
}

func ValidateAlertAckStatus(value string) error {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "", "unacked", "acked", "resolved":
		return nil
	default:
		return ErrInvalidAlertAckStatus
	}
}

func (s *AlertService) AckEventContext(
	ctx context.Context,
	id uint64,
	scope string,
	ackStatus string,
	actorID uint64,
	actorName string,
	ackNote string,
) (*localmodel.MonitorAlertEvent, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	status := strings.ToLower(strings.TrimSpace(ackStatus))
	if status == "" {
		status = "acked"
	}
	if err := ValidateAlertAckStatus(status); err != nil {
		return nil, err
	}
	gov, ok := s.store.(alertGovernanceStore)
	if !ok {
		return nil, ErrAlertStoreUnavailable
	}
	return gov.AckAlertEventContext(ctx, id, scope, status, actorID, actorName, ackNote)
}

func (s *AlertService) SilenceRuleContext(ctx context.Context, id uint, durationMinutes int) (*localmodel.MonitorAlertRule, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	if durationMinutes < 0 || durationMinutes > 43200 {
		return nil, ErrInvalidAlertSilence
	}
	gov, ok := s.store.(alertGovernanceStore)
	if !ok {
		return nil, ErrAlertStoreUnavailable
	}
	var until *time.Time
	if durationMinutes > 0 {
		t := s.now().UTC().Add(time.Duration(durationMinutes) * time.Minute)
		until = &t
	}
	return gov.SilenceRuleContext(ctx, id, until)
}

func (s *AlertService) ListSilencesContext(ctx context.Context) ([]localmodel.MonitorAlertSilence, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	gov, ok := s.store.(alertGovernanceStore)
	if !ok {
		return nil, ErrAlertStoreUnavailable
	}
	return gov.ListSilencesContext(ctx)
}

func (s *AlertService) CreateSilenceContext(ctx context.Context, in AlertSilenceInput) (*localmodel.MonitorAlertSilence, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	name := strings.TrimSpace(in.Name)
	if name == "" || len(name) > 120 {
		return nil, ErrInvalidAlertSilence
	}
	if in.StartsAt.IsZero() || in.EndsAt.IsZero() || !in.EndsAt.After(in.StartsAt) {
		return nil, ErrInvalidAlertSilence
	}
	sev := strings.ToLower(strings.TrimSpace(in.Severity))
	if err := ValidateAlertSeverity(sev); err != nil {
		return nil, err
	}
	gov, ok := s.store.(alertGovernanceStore)
	if !ok {
		return nil, ErrAlertStoreUnavailable
	}
	row := &localmodel.MonitorAlertSilence{
		Name:          name,
		MetricPattern: strings.TrimSpace(in.MetricPattern),
		TargetPattern: strings.TrimSpace(in.TargetPattern),
		Severity:      sev,
		StartsAt:      in.StartsAt.UTC(),
		EndsAt:        in.EndsAt.UTC(),
		Comment:       strings.TrimSpace(in.Comment),
		Enabled:       in.Enabled,
		CreatedBy:     in.CreatedBy,
		CreatedByName: strings.TrimSpace(in.CreatedByName),
	}
	if err := gov.CreateSilenceContext(ctx, row); err != nil {
		return nil, err
	}
	return row, nil
}

func (s *AlertService) UpdateSilenceContext(ctx context.Context, id uint, updates map[string]any) (*localmodel.MonitorAlertSilence, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	gov, ok := s.store.(alertGovernanceStore)
	if !ok {
		return nil, ErrAlertStoreUnavailable
	}
	return gov.UpdateSilenceContext(ctx, id, updates)
}

func (s *AlertService) DeleteSilenceContext(ctx context.Context, id uint) error {
	if err := s.ready(); err != nil {
		return err
	}
	gov, ok := s.store.(alertGovernanceStore)
	if !ok {
		return ErrAlertStoreUnavailable
	}
	return gov.DeleteSilenceContext(ctx, id)
}
