package localmodel

import "time"

// Valid department node types for HR org chart rendering.
const (
	DeptNodeTypeCompany      = "company"
	DeptNodeTypeExecutive    = "executive"
	DeptNodeTypeDept         = "dept"
	DeptNodeTypeTeam         = "team"
	DeptNodeTypeFunction     = "function"
	DeptNodeTypeVirtualGroup = "virtual_group"
)

// IsValidDepartmentNodeType reports whether nodeType is a supported org-chart node type.
func IsValidDepartmentNodeType(nodeType string) bool {
	switch nodeType {
	case DeptNodeTypeCompany,
		DeptNodeTypeExecutive,
		DeptNodeTypeDept,
		DeptNodeTypeTeam,
		DeptNodeTypeFunction,
		DeptNodeTypeVirtualGroup:
		return true
	default:
		return false
	}
}

// Valid secondary department relation types.
const (
	UserDeptRelationDotted   = "dotted"
	UserDeptRelationPartTime = "part_time"
)

// IsValidUserDeptRelation reports whether relationType is supported.
func IsValidUserDeptRelation(relationType string) bool {
	return relationType == UserDeptRelationDotted || relationType == UserDeptRelationPartTime
}

// Valid headcount slot statuses.
const (
	HeadcountStatusOpen    = "open"
	HeadcountStatusOffered = "offered"
	HeadcountStatusFilled  = "filled"
	HeadcountStatusClosed  = "closed"
)

// IsValidHeadcountStatus reports whether status is a valid headcount status.
func IsValidHeadcountStatus(status string) bool {
	switch status {
	case HeadcountStatusOpen, HeadcountStatusOffered, HeadcountStatusFilled, HeadcountStatusClosed:
		return true
	default:
		return false
	}
}

// Department stores organization hierarchy data.
type Department struct {
	ID       uint   `gorm:"primaryKey" json:"id"`
	TenantID uint   `gorm:"not null;default:1;uniqueIndex:ux_depts_tenant_code,priority:1;index" json:"tenant_id"`
	Name     string `gorm:"size:100;not null" json:"name"`
	Code     string `gorm:"size:50;uniqueIndex:ux_depts_tenant_code,priority:2" json:"code"`
	ParentID uint   `gorm:"default:0;index" json:"parent_id"`
	NodeType string `gorm:"size:24;not null;default:'dept'" json:"node_type"`
	Leader   string `gorm:"size:50" json:"leader"`
	// LeaderUserID 部门主管用户 id（0=未设）。bpm dept_leader 审批人规则据此
	// 取主管（Leader 字符串仅展示用）；不做级联校验，用户删除后由审批侧
	// emptyFallback 兜底。列由 goose 迁移 000025 添加（identity/migrations）。
	LeaderUserID uint64       `gorm:"not null;default:0" json:"leader_user_id"`
	Phone        string       `gorm:"size:20" json:"phone"`
	Email        string       `gorm:"size:100" json:"email"`
	Sort         int          `gorm:"default:0" json:"sort"`
	Status       int8         `gorm:"default:1" json:"status"`
	CreatedAt    time.Time    `json:"created_at"`
	UpdatedAt    time.Time    `json:"updated_at"`
	Children     []Department `gorm:"-" json:"children,omitempty"`
}

// UserDepartment stores secondary / dotted-line / part-time department memberships.
type UserDepartment struct {
	ID           uint      `gorm:"primaryKey" json:"id"`
	TenantID     uint      `gorm:"not null;default:1;index" json:"tenant_id"`
	UserID       uint      `gorm:"not null;index" json:"user_id"`
	DepartmentID uint      `gorm:"not null;index" json:"department_id"`
	RelationType string    `gorm:"size:24;not null;default:'dotted'" json:"relation_type"`
	RoleTitle    string    `gorm:"size:64;not null;default:''" json:"role_title"`
	Sort         int       `gorm:"not null;default:0" json:"sort"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

func (UserDepartment) TableName() string { return "user_departments" }

// DeptHeadcount stores hiring / pending-onboarding headcount slots under a department.
type DeptHeadcount struct {
	ID            uint      `gorm:"primaryKey" json:"id"`
	TenantID      uint      `gorm:"not null;default:1;index" json:"tenant_id"`
	DepartmentID  uint      `gorm:"not null;index" json:"department_id"`
	PostID        uint      `gorm:"not null;default:0" json:"post_id"`
	Title         string    `gorm:"size:100;not null" json:"title"`
	JobLevel      string    `gorm:"size:24;not null;default:''" json:"job_level"`
	Status        string    `gorm:"size:24;not null;default:'open'" json:"status"`
	CandidateName string    `gorm:"size:64;not null;default:''" json:"candidate_name"`
	Remark        string    `gorm:"size:255;not null;default:''" json:"remark"`
	Sort          int       `gorm:"not null;default:0" json:"sort"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

func (DeptHeadcount) TableName() string { return "dept_headcounts" }
