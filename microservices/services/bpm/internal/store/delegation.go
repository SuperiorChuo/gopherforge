package store

import (
	"errors"
	"github.com/go-admin-kit/services/shared/pkg/dbscope"
	"strings"
	"time"

	"github.com/go-admin-kit/services/bpm/internal/model"
)

var (
	ErrDelegationSelf      = errors.New("代理人不能与委托人为同一人")
	ErrDelegationTimeRange = errors.New("代理结束时间必须晚于开始时间")
	ErrDelegationInvalid   = errors.New("委托人与代理人均不能为空")
)

// ListDelegationRules 查询审批代理人规则；allScope=true 仅限管理员查租户全量，
// 否则仅返回与当前用户相关的规则（作为委托人或代理人）。
func (s *Store) ListDelegationRules(tenantID, userID uint64, allScope bool) ([]model.DelegationRule, error) {
	q := tenantQ(dbscope.Tenant(s.db, tenantID).Model(&model.DelegationRule{}), tenantID)
	if !allScope {
		q = q.Where("principal_user_id = ? OR proxy_user_id = ?", userID, userID)
	}
	var list []model.DelegationRule
	if err := q.Order("id DESC").Limit(200).Find(&list).Error; err != nil {
		return nil, err
	}
	return list, nil
}

func (s *Store) GetDelegationRule(id, tenantID uint64) (*model.DelegationRule, error) {
	var r model.DelegationRule
	if err := tenantQ(dbscope.Tenant(s.db, tenantID), tenantID).Where("id = ?", id).First(&r).Error; err != nil {
		return nil, err
	}
	return &r, nil
}

func (s *Store) CreateDelegationRule(r *model.DelegationRule) error {
	if r.PrincipalUserID == 0 || r.ProxyUserID == 0 {
		return ErrDelegationInvalid
	}
	if r.PrincipalUserID == r.ProxyUserID {
		return ErrDelegationSelf
	}
	if r.StartAt.IsZero() || r.EndAt.IsZero() || !r.EndAt.After(r.StartAt) {
		return ErrDelegationTimeRange
	}
	r.DefinitionKey = strings.TrimSpace(r.DefinitionKey)
	r.Reason = strings.TrimSpace(r.Reason)
	return dbscope.Tenant(s.db, r.TenantID).Create(r).Error
}

func (s *Store) UpdateDelegationRule(r *model.DelegationRule) error {
	if r.PrincipalUserID == 0 || r.ProxyUserID == 0 {
		return ErrDelegationInvalid
	}
	if r.PrincipalUserID == r.ProxyUserID {
		return ErrDelegationSelf
	}
	if r.StartAt.IsZero() || r.EndAt.IsZero() || !r.EndAt.After(r.StartAt) {
		return ErrDelegationTimeRange
	}
	r.DefinitionKey = strings.TrimSpace(r.DefinitionKey)
	r.Reason = strings.TrimSpace(r.Reason)
	r.UpdatedAt = time.Now()
	return dbscope.Tenant(s.db, r.TenantID).Save(r).Error
}

func (s *Store) DeleteDelegationRule(id, tenantID uint64) error {
	return tenantQ(dbscope.Tenant(s.db, tenantID), tenantID).Where("id = ?", id).Delete(&model.DelegationRule{}).Error
}
