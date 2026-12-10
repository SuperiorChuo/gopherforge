// Package form 声明式表单 Schema（流程表单模式，设计文档 bpm-form-builder.md）：
// definition.form_schema 的解析、发布校验与发起快照的服务端权威校验。
package form

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// 字段类型。
const (
	TypeInput    = "input"
	TypeTextarea = "textarea"
	TypeNumber   = "number"
	TypeAmount   = "amount" // 存分（int64），渲染时元展示
	TypeSelect   = "select"
	TypeRadio    = "radio"
	TypeCheckbox = "checkbox" // 多选字符串数组
	TypeDate     = "date"     // YYYY-MM-DD 字符串
	TypeDateTime = "datetime" // YYYY-MM-DD HH:mm[:ss] 或 RFC3339
	TypeSwitch   = "switch"
	TypeFile     = "file"     // 附件数组 [{name,url,size}] 或 URL 数组
	TypeUser     = "user"     // 人员（ID 或 {id,name}）
	TypeDept     = "dept"     // 部门（ID 或 {id,name}）
	TypeSubtable = "subtable" // 明细子表（[]map[string]any）
)

// MaxFields 单表单字段数上限。
const MaxFields = 50

// 字段权限：审批节点 fieldPerms 的合法值。
const (
	PermHidden   = "hidden"
	PermReadonly = "readonly"
	PermEditable = "editable"
)

var keyRe = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)

// Schema 表单结构。
type Schema struct {
	Version int     `json:"version"`
	Fields  []Field `json:"fields"`
}

// VisibleRule 字段条件显隐联动规则（前端渲染与提交时生效）。
type VisibleRule struct {
	Field string `json:"field"`
	Op    string `json:"op"` // eq | ne | in | gt | lt | empty | not_empty
	Value any    `json:"value,omitempty"`
}

// Field 单个字段声明。
type Field struct {
	Key         string       `json:"key"`
	Label       string       `json:"label"`
	Type        string       `json:"type"`
	Required    bool         `json:"required,omitempty"`
	Placeholder string       `json:"placeholder,omitempty"`
	Options     []string     `json:"options,omitempty"`
	Min         *float64     `json:"min,omitempty"`
	Max         *float64     `json:"max,omitempty"`
	Rows        int          `json:"rows,omitempty"`
	Columns     []Field      `json:"columns,omitempty"`
	VisibleWhen *VisibleRule `json:"visibleWhen,omitempty"`
}

// Parse 解析 form_schema（空 / "null" / "{}" 视为无表单，返回 nil）。
func Parse(raw []byte) (*Schema, error) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" || trimmed == "{}" {
		return nil, nil
	}
	var s Schema
	if err := json.Unmarshal(raw, &s); err != nil {
		return nil, fmt.Errorf("表单 Schema JSON 解析失败: %w", err)
	}
	if len(s.Fields) == 0 {
		return nil, nil
	}
	return &s, nil
}

// Keys 字段 key 列表（发布时覆盖 start.formFields）。
func (s *Schema) Keys() []string {
	if s == nil {
		return nil
	}
	out := make([]string, 0, len(s.Fields))
	for _, f := range s.Fields {
		out = append(out, f.Key)
	}
	return out
}

// FieldByKey 按 key 取字段；未找到返回 nil。
func (s *Schema) FieldByKey(key string) *Field {
	if s == nil {
		return nil
	}
	for i := range s.Fields {
		if s.Fields[i].Key == key {
			return &s.Fields[i]
		}
	}
	return nil
}

// Validate 发布时校验：key 合法且唯一、类型合法、select/radio 有选项、字段数上限。
func (s *Schema) Validate() error {
	if s == nil {
		return errors.New("表单 Schema 为空")
	}
	if len(s.Fields) > MaxFields {
		return fmt.Errorf("表单字段数超过上限 %d", MaxFields)
	}
	seen := map[string]bool{}
	for i := range s.Fields {
		f := &s.Fields[i]
		if !keyRe.MatchString(f.Key) {
			return fmt.Errorf("字段 key「%s」非法（小写字母开头，仅小写字母/数字/下划线）", f.Key)
		}
		if seen[f.Key] {
			return fmt.Errorf("字段 key 重复: %s", f.Key)
		}
		seen[f.Key] = true
		if strings.TrimSpace(f.Label) == "" {
			return fmt.Errorf("字段「%s」缺少显示名", f.Key)
		}
		switch f.Type {
		case TypeInput, TypeTextarea, TypeNumber, TypeAmount, TypeDate, TypeDateTime, TypeSwitch, TypeFile, TypeUser, TypeDept:
		case TypeSelect, TypeRadio, TypeCheckbox:
			if len(f.Options) == 0 {
				return fmt.Errorf("字段「%s」（%s）需要至少一个选项", f.Label, f.Type)
			}
			optSeen := map[string]bool{}
			for _, opt := range f.Options {
				if strings.TrimSpace(opt) == "" {
					return fmt.Errorf("字段「%s」存在空选项", f.Label)
				}
				if optSeen[opt] {
					return fmt.Errorf("字段「%s」选项重复: %s", f.Label, opt)
				}
				optSeen[opt] = true
			}
		case TypeSubtable:
			if len(f.Columns) == 0 {
				return fmt.Errorf("子表字段「%s」至少需要一个列定义", f.Label)
			}
			if len(f.Columns) > 20 {
				return fmt.Errorf("子表字段「%s」列数超过上限 20", f.Label)
			}
			colSeen := map[string]bool{}
			for _, col := range f.Columns {
				if !keyRe.MatchString(col.Key) || strings.TrimSpace(col.Label) == "" {
					return fmt.Errorf("子表「%s」列「%s」配置非法", f.Label, col.Key)
				}
				if colSeen[col.Key] {
					return fmt.Errorf("子表「%s」列 key 重复: %s", f.Label, col.Key)
				}
				colSeen[col.Key] = true
				if col.Type == TypeSubtable {
					return fmt.Errorf("子表「%s」不支持嵌套子表", f.Label)
				}
			}
		default:
			return fmt.Errorf("字段「%s」类型未知: %s", f.Label, f.Type)
		}
		if f.Min != nil && f.Max != nil && *f.Min > *f.Max {
			return fmt.Errorf("字段「%s」min 不能大于 max", f.Label)
		}
	}
	return nil
}

// ValidateFieldPerms 校验审批节点的字段权限：key 须在 Schema 内、值为 hidden / readonly / editable。
func (s *Schema) ValidateFieldPerms(nodeName string, perms map[string]string) error {
	for key, perm := range perms {
		if perm != PermHidden && perm != PermReadonly && perm != PermEditable {
			return fmt.Errorf("节点「%s」字段「%s」的权限值未知: %s", nodeName, key, perm)
		}
		if s == nil || s.FieldByKey(key) == nil {
			return fmt.Errorf("节点「%s」的字段权限引用了表单中不存在的字段: %s", nodeName, key)
		}
	}
	return nil
}

// validateFieldValue 校验并规范化单个字段值。
func validateFieldValue(f *Field, v any) (any, error) {
	switch f.Type {
	case TypeInput, TypeTextarea, TypeDate, TypeDateTime:
		str, isStr := v.(string)
		if !isStr {
			return nil, fmt.Errorf("「%s」应为文本", f.Label)
		}
		if f.Type == TypeDate && !dateRe.MatchString(str) {
			return nil, fmt.Errorf("「%s」应为 YYYY-MM-DD 日期", f.Label)
		}
		if f.Type == TypeDateTime && len(strings.TrimSpace(str)) < 10 {
			return nil, fmt.Errorf("「%s」应为有效日期时间", f.Label)
		}
		if len(str) > 4000 {
			return nil, fmt.Errorf("「%s」超长", f.Label)
		}
		return str, nil
	case TypeNumber, TypeAmount:
		n, isNum := v.(float64)
		if !isNum {
			return nil, fmt.Errorf("「%s」应为数字", f.Label)
		}
		if f.Type == TypeAmount && n != float64(int64(n)) {
			return nil, fmt.Errorf("「%s」金额应为整数分", f.Label)
		}
		if f.Min != nil && n < *f.Min {
			return nil, fmt.Errorf("「%s」不能小于 %v", f.Label, *f.Min)
		}
		if f.Max != nil && n > *f.Max {
			return nil, fmt.Errorf("「%s」不能大于 %v", f.Label, *f.Max)
		}
		return n, nil
	case TypeSelect, TypeRadio:
		str, isStr := v.(string)
		if !isStr {
			return nil, fmt.Errorf("「%s」应为选项值", f.Label)
		}
		hit := false
		for _, opt := range f.Options {
			if opt == str {
				hit = true
				break
			}
		}
		if !hit {
			return nil, fmt.Errorf("「%s」的值不在选项内", f.Label)
		}
		return str, nil
	case TypeCheckbox:
		arr, isArr := v.([]any)
		if !isArr {
			return nil, fmt.Errorf("「%s」应为多选数组", f.Label)
		}
		optSet := map[string]bool{}
		for _, opt := range f.Options {
			optSet[opt] = true
		}
		clean := make([]string, 0, len(arr))
		for _, item := range arr {
			str, ok := item.(string)
			if !ok || !optSet[str] {
				return nil, fmt.Errorf("「%s」包含不在选项内的值", f.Label)
			}
			clean = append(clean, str)
		}
		return clean, nil
	case TypeSwitch:
		b, isBool := v.(bool)
		if !isBool {
			return nil, fmt.Errorf("「%s」应为开关值", f.Label)
		}
		return b, nil
	case TypeUser, TypeDept:
		switch val := v.(type) {
		case float64:
			if val <= 0 {
				return nil, fmt.Errorf("「%s」ID 无效", f.Label)
			}
			return val, nil
		case string:
			if strings.TrimSpace(val) == "" {
				return nil, fmt.Errorf("「%s」不能为空", f.Label)
			}
			return strings.TrimSpace(val), nil
		default:
			return nil, fmt.Errorf("「%s」应为有效人员/部门标识", f.Label)
		}
	case TypeFile:
		arr, isArr := v.([]any)
		if !isArr {
			return nil, fmt.Errorf("「%s」应为附件列表", f.Label)
		}
		if len(arr) > 20 {
			return nil, fmt.Errorf("「%s」附件数量不能超过 20 个", f.Label)
		}
		return arr, nil
	case TypeSubtable:
		rows, isArr := v.([]any)
		if !isArr {
			return nil, fmt.Errorf("「%s」应为子表明细数组", f.Label)
		}
		if len(rows) > 100 {
			return nil, fmt.Errorf("「%s」明细行数不能超过 100 行", f.Label)
		}
		colMap := map[string]*Field{}
		for i := range f.Columns {
			colMap[f.Columns[i].Key] = &f.Columns[i]
		}
		cleanRows := make([]map[string]any, 0, len(rows))
		for idx, rawRow := range rows {
			rm, ok := rawRow.(map[string]any)
			if !ok {
				return nil, fmt.Errorf("「%s」第 %d 行格式非法", f.Label, idx+1)
			}
			cleanRow := map[string]any{}
			for k, cv := range rm {
				col := colMap[k]
				if col == nil || cv == nil || cv == "" {
					continue
				}
				norm, err := validateFieldValue(col, cv)
				if err != nil {
					return nil, fmt.Errorf("「%s」第 %d 行: %w", f.Label, idx+1, err)
				}
				cleanRow[k] = norm
			}
			cleanRows = append(cleanRows, cleanRow)
		}
		return cleanRows, nil
	default:
		return v, nil
	}
}

// ValidatePartialUpdates 审批节点编辑字段回写校验：仅允许 editableKeys 中的字段。
func (s *Schema) ValidatePartialUpdates(updates map[string]any, editableKeys map[string]bool) (map[string]any, error) {
	if len(updates) == 0 {
		return nil, nil
	}
	clean := make(map[string]any, len(updates))
	for k, v := range updates {
		if !editableKeys[k] {
			return nil, fmt.Errorf("字段「%s」在当前节点不可编辑", k)
		}
		if s == nil {
			clean[k] = v
			continue
		}
		f := s.FieldByKey(k)
		if f == nil {
			return nil, fmt.Errorf("表单未声明字段: %s", k)
		}
		if v == nil || v == "" {
			if f.Required {
				return nil, fmt.Errorf("「%s」为必填项", f.Label)
			}
			clean[k] = v
			continue
		}
		norm, err := validateFieldValue(f, v)
		if err != nil {
			return nil, err
		}
		clean[k] = norm
	}
	return clean, nil
}

// ValidateSnapshot 发起时的服务端权威校验：必填、类型、选项、范围；
// 拒绝 Schema 外字段（防夹带）。返回规范化后的快照（仅含声明字段）。
func (s *Schema) ValidateSnapshot(raw []byte) ([]byte, error) {
	if s == nil {
		return nil, errors.New("该流程未配置表单")
	}
	m := map[string]any{}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &m); err != nil {
			return nil, fmt.Errorf("表单数据解析失败: %w", err)
		}
	}
	for key := range m {
		if s.FieldByKey(key) == nil {
			return nil, fmt.Errorf("表单数据包含未声明字段: %s", key)
		}
	}
	out := map[string]any{}
	for i := range s.Fields {
		f := &s.Fields[i]
		v, exists := m[f.Key]
		isEmpty := !exists || v == nil || v == ""
		if !isEmpty {
			if arr, ok := v.([]any); ok && len(arr) == 0 {
				isEmpty = true
			}
		}
		if isEmpty {
			if f.Required {
				return nil, fmt.Errorf("「%s」为必填项", f.Label)
			}
			continue
		}
		norm, err := validateFieldValue(f, v)
		if err != nil {
			return nil, err
		}
		out[f.Key] = norm
	}
	return json.Marshal(out)
}

var dateRe = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)
