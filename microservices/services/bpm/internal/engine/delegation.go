package engine

import (
	"time"

	"github.com/go-admin-kit/services/bpm/internal/model"
	"gorm.io/gorm"
)

// resolveAutoProxy 查询用户在当前时刻针对指定流程定义是否命中生效的审批代理人规则。
// 优先匹配指定 definition_key 的规则，其次匹配全流程兜底规则（definition_key = ''）。
// 仅做单跳代理（不级联二次代理），天然杜绝循环代理与责任漂移。
func resolveAutoProxy(tx *gorm.DB, tenantID, principalID uint64, defKey string, now time.Time) (uint64, *model.DelegationRule) {
	if principalID == 0 {
		return 0, nil
	}
	var rules []model.DelegationRule
	err := tx.Where(
		"tenant_id = ? AND principal_user_id = ? AND enabled = ? AND start_at <= ? AND end_at >= ? AND (definition_key = '' OR definition_key = ?)",
		tenantID, principalID, true, now, now, defKey,
	).Order("id DESC").Limit(20).Find(&rules).Error
	if err != nil || len(rules) == 0 {
		return 0, nil
	}
	var fallback *model.DelegationRule
	for i := range rules {
		r := &rules[i]
		if r.ProxyUserID == 0 || r.ProxyUserID == principalID {
			continue
		}
		if defKey != "" && r.DefinitionKey == defKey {
			return r.ProxyUserID, r
		}
		if r.DefinitionKey == "" && fallback == nil {
			fallback = r
		}
	}
	if fallback != nil {
		return fallback.ProxyUserID, fallback
	}
	return 0, nil
}
