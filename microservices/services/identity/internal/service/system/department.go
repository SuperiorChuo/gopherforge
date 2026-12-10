package system

import (
	"context"
	"errors"
	"time"

	systemdao "github.com/go-admin-kit/services/identity/internal/dao/system"
	localmodel "github.com/go-admin-kit/services/identity/internal/model"
	"github.com/go-admin-kit/services/shared/pkg/authz"
	"github.com/go-admin-kit/services/shared/pkg/logger"
	"github.com/go-admin-kit/services/shared/pkg/pagination"
	"github.com/go-admin-kit/services/shared/pkg/tenant"
	"gorm.io/gorm"
)

type departmentDAO interface {
	GetByIDContext(ctx context.Context, id uint) (*localmodel.Department, error)
	GetByCodeContext(ctx context.Context, code string) (*localmodel.Department, error)
	GetListContext(ctx context.Context, req pagination.PageRequest, keyword string, status *int8) ([]localmodel.Department, int64, error)
	GetAllContext(ctx context.Context, status *int8) ([]localmodel.Department, error)
	GetTreeContext(ctx context.Context, status *int8) ([]localmodel.Department, error)
	CreateContext(ctx context.Context, dept *localmodel.Department) error
	UpdateContext(ctx context.Context, dept *localmodel.Department) error
	DeleteContext(ctx context.Context, id uint) error
	GetChildrenIDsContext(ctx context.Context, parentID uint) ([]uint, error)
}

type DepartmentService struct {
	deptDAO departmentDAO
	orgDAO  orgChartDAO
}

// NewDepartmentServiceWithDB builds a DepartmentService backed by an injected
// database handle.
func NewDepartmentServiceWithDB(db *gorm.DB) DepartmentService {
	return DepartmentService{
		deptDAO: systemdao.NewDepartmentDAO(db),
		orgDAO:  systemdao.NewOrgChartDAO(db),
	}
}

const departmentTreeInvalidationTimeout = 2 * time.Second

func warnDepartmentTreeInvalidation(err error) {
	if err == nil || logger.Logger == nil {
		return
	}
	logger.Warn("department tree cache invalidation failed", logger.Err(err))
}

func departmentTreeInvalidationContext(ctx context.Context) (context.Context, context.CancelFunc) {
	base := context.Background()
	if ctx != nil {
		base = context.WithoutCancel(ctx)
	}
	return context.WithTimeout(base, departmentTreeInvalidationTimeout)
}

func (s *DepartmentService) dao() departmentDAO {
	if s.deptDAO != nil {
		return s.deptDAO
	}
	return &systemdao.DepartmentDAO{}
}

type DepartmentListRequest struct {
	pagination.PageRequest
	Keyword string `json:"keyword" form:"keyword"`
	Status  *int8  `json:"status" form:"status"`
}

type CreateDepartmentRequest struct {
	Name     string `json:"name" binding:"required"`
	Code     string `json:"code" binding:"required"`
	ParentID uint   `json:"parent_id"`
	NodeType string `json:"node_type"`
	Leader   string `json:"leader"`
	// LeaderUserID 部门主管用户 id（0=未设；不做存在性级联校验）
	LeaderUserID uint64 `json:"leader_user_id"`
	Phone        string `json:"phone"`
	Email        string `json:"email"`
	Sort         int    `json:"sort"`
	Status       int8   `json:"status"`
}

type UpdateDepartmentRequest struct {
	Name     string `json:"name"`
	ParentID *uint  `json:"parent_id"`
	NodeType string `json:"node_type"`
	Leader   string `json:"leader"`
	// LeaderUserID 指针区分"未传"与"清空为 0"
	LeaderUserID *uint64 `json:"leader_user_id"`
	Phone        string  `json:"phone"`
	Email        string  `json:"email"`
	Sort         *int    `json:"sort"`
	Status       *int8   `json:"status"`
}

var (
	ErrDepartmentCodeAlreadyExists = errors.New("department code already exists")
	ErrDepartmentNotFound          = errors.New("department does not exist")
	ErrParentDepartmentNotFound    = errors.New("parent department does not exist")
	ErrDepartmentSelfParent        = errors.New("department cannot be its own parent")
	ErrDepartmentHasChildren       = systemdao.ErrDepartmentHasChildren
	ErrDepartmentHasUsers          = systemdao.ErrDepartmentHasUsers
)

func (s *DepartmentService) GetByIDContext(ctx context.Context, id uint) (*localmodel.Department, error) {
	dept, err := s.dao().GetByIDContext(ctx, id)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrDepartmentNotFound
		}
		return nil, err
	}
	return dept, nil
}

func (s *DepartmentService) GetListContext(ctx context.Context, req DepartmentListRequest) ([]localmodel.Department, int64, error) {
	return s.dao().GetListContext(ctx, req.PageRequest, req.Keyword, req.Status)
}

func (s *DepartmentService) GetAllContext(ctx context.Context, status *int8) ([]localmodel.Department, error) {
	return s.dao().GetAllContext(ctx, status)
}

func (s *DepartmentService) GetTreeContext(ctx context.Context, status *int8) ([]localmodel.Department, error) {
	return s.dao().GetTreeContext(ctx, status)
}

func (s *DepartmentService) CreateContext(ctx context.Context, req CreateDepartmentRequest) (*localmodel.Department, error) {
	dao := s.dao()
	if _, err := dao.GetByCodeContext(ctx, req.Code); err == nil {
		return nil, ErrDepartmentCodeAlreadyExists
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}

	if req.ParentID > 0 {
		if _, err := dao.GetByIDContext(ctx, req.ParentID); err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, ErrParentDepartmentNotFound
			}
			return nil, err
		}
	}

	nodeType := req.NodeType
	if nodeType == "" {
		nodeType = localmodel.DeptNodeTypeDept
	}
	if !localmodel.IsValidDepartmentNodeType(nodeType) {
		return nil, ErrInvalidDepartmentNodeType
	}

	dept := &localmodel.Department{
		TenantID:     tenant.Normalize(tenant.FromContext(ctx)),
		Name:         req.Name,
		Code:         req.Code,
		ParentID:     req.ParentID,
		NodeType:     nodeType,
		Leader:       req.Leader,
		LeaderUserID: req.LeaderUserID,
		Phone:        req.Phone,
		Email:        req.Email,
		Sort:         req.Sort,
		Status:       req.Status,
	}
	if dept.Status == 0 {
		dept.Status = 1
	}

	if err := dao.CreateContext(ctx, dept); err != nil {
		return nil, err
	}
	invalidateCtx, cancel := departmentTreeInvalidationContext(ctx)
	defer cancel()
	warnDepartmentTreeInvalidation(authz.InvalidateDepartmentTreeCacheContext(invalidateCtx))
	return dept, nil
}

func (s *DepartmentService) UpdateContext(ctx context.Context, id uint, req UpdateDepartmentRequest) (*localmodel.Department, error) {
	dao := s.dao()
	dept, err := dao.GetByIDContext(ctx, id)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrDepartmentNotFound
		}
		return nil, err
	}

	if req.ParentID != nil {
		if *req.ParentID == id {
			return nil, ErrDepartmentSelfParent
		}
		if *req.ParentID > 0 {
			if _, err := dao.GetByIDContext(ctx, *req.ParentID); err != nil {
				if errors.Is(err, gorm.ErrRecordNotFound) {
					return nil, ErrParentDepartmentNotFound
				}
				return nil, err
			}
			// Guard against ancestor-descendant cycles.
			childIDs, err := dao.GetChildrenIDsContext(ctx, id)
			if err != nil {
				return nil, err
			}
			for _, cid := range childIDs {
				if cid == *req.ParentID {
					return nil, ErrDepartmentParentIsDescendant
				}
			}
		}
		dept.ParentID = *req.ParentID
	}

	if req.NodeType != "" {
		if !localmodel.IsValidDepartmentNodeType(req.NodeType) {
			return nil, ErrInvalidDepartmentNodeType
		}
		dept.NodeType = req.NodeType
	}

	if req.Name != "" {
		dept.Name = req.Name
	}
	if req.Leader != "" {
		dept.Leader = req.Leader
	}
	if req.LeaderUserID != nil {
		dept.LeaderUserID = *req.LeaderUserID // 0=清空主管，允许
	}
	if req.Phone != "" {
		dept.Phone = req.Phone
	}
	if req.Email != "" {
		dept.Email = req.Email
	}
	if req.Sort != nil {
		dept.Sort = *req.Sort
	}
	if req.Status != nil {
		dept.Status = *req.Status
	}

	if err := dao.UpdateContext(ctx, dept); err != nil {
		return nil, err
	}
	invalidateCtx, cancel := departmentTreeInvalidationContext(ctx)
	defer cancel()
	warnDepartmentTreeInvalidation(authz.InvalidateDepartmentTreeCacheContext(invalidateCtx))
	return dept, nil
}

func (s *DepartmentService) DeleteContext(ctx context.Context, id uint) error {
	if s.orgDAO != nil {
		dotted, openHC, err := s.orgDAO.CountActiveRefsForDeptDeleteContext(ctx, id)
		if err != nil {
			return err
		}
		if dotted > 0 {
			return ErrDepartmentHasDottedMembers
		}
		if openHC > 0 {
			return ErrDepartmentHasActiveHeadcounts
		}
	}
	if err := s.dao().DeleteContext(ctx, id); err != nil {
		return err
	}
	if s.orgDAO != nil {
		_ = s.orgDAO.CleanupClosedHeadcountsForDeptContext(ctx, id)
	}
	invalidateCtx, cancel := departmentTreeInvalidationContext(ctx)
	defer cancel()
	warnDepartmentTreeInvalidation(authz.InvalidateDepartmentTreeCacheContext(invalidateCtx))
	return nil
}

func (s *DepartmentService) GetChildrenIDsContext(ctx context.Context, parentID uint) ([]uint, error) {
	return s.dao().GetChildrenIDsContext(ctx, parentID)
}
