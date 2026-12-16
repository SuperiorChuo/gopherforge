package system

import (
	"context"

	localmodel "github.com/go-admin-kit/services/identity/internal/model"
	"github.com/go-admin-kit/services/shared/pkg/dbscope"
	"github.com/go-admin-kit/services/shared/pkg/pagination"
	"gorm.io/gorm"
)

type DepartmentDAO struct {
	db *gorm.DB
}

func NewDepartmentDAO(db *gorm.DB) *DepartmentDAO {
	return &DepartmentDAO{db: db}
}

func (d *DepartmentDAO) dbWithContext(ctx context.Context) *gorm.DB {
	if ctx == nil {
		ctx = context.Background()
	}
	return d.db.WithContext(ctx)
}

func (d *DepartmentDAO) GetByIDContext(ctx context.Context, id uint) (*localmodel.Department, error) {
	var dept localmodel.Department
	result := d.dbWithContext(ctx).First(&dept, id)
	return &dept, result.Error
}

func (d *DepartmentDAO) GetByCodeContext(ctx context.Context, code string) (*localmodel.Department, error) {
	tid, crossTenant, err := requireTenantScope(ctx)
	if err != nil {
		return nil, err
	}
	var dept localmodel.Department
	var q *gorm.DB
	if crossTenant {
		q = dbscope.System(d.dbWithContext(ctx)).Where("code = ?", code)
	} else {
		q = dbscope.Tenant(d.dbWithContext(ctx), uint64(tid)).Where("code = ? AND tenant_id = ?", code, tid)
	}
	result := q.First(&dept)
	return &dept, result.Error
}

func (d *DepartmentDAO) GetListContext(ctx context.Context, req pagination.PageRequest, keyword string, status *int8) ([]localmodel.Department, int64, error) {
	tid, crossTenant, err := requireTenantScope(ctx)
	if err != nil {
		return nil, 0, err
	}
	var depts []localmodel.Department
	var total int64

	var query *gorm.DB
	if crossTenant {
		query = dbscope.System(d.dbWithContext(ctx)).Model(&localmodel.Department{})
	} else {
		query = dbscope.Tenant(d.dbWithContext(ctx), uint64(tid)).Model(&localmodel.Department{}).Where("departments.tenant_id = ?", tid)
	}
	if keyword != "" {
		query = query.Where("name LIKE ? OR code LIKE ? OR leader LIKE ?",
			"%"+keyword+"%", "%"+keyword+"%", "%"+keyword+"%")
	}
	if status != nil {
		query = query.Where("status = ?", *status)
	}

	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	result := query.Scopes(pagination.Paginate(req)).
		Order("parent_id ASC, sort ASC, created_at ASC").
		Find(&depts)

	return depts, total, result.Error
}

func (d *DepartmentDAO) GetAllContext(ctx context.Context, status *int8) ([]localmodel.Department, error) {
	tid, crossTenant, err := requireTenantScope(ctx)
	if err != nil {
		return nil, err
	}
	var depts []localmodel.Department
	var query *gorm.DB
	if crossTenant {
		query = dbscope.System(d.dbWithContext(ctx)).Model(&localmodel.Department{})
	} else {
		query = dbscope.Tenant(d.dbWithContext(ctx), uint64(tid)).Model(&localmodel.Department{}).Where("departments.tenant_id = ?", tid)
	}
	if status != nil {
		query = query.Where("status = ?", *status)
	}
	//nolint:unbounded-find -- full tenant department list for tree assembly; callers expect single query.
	result := query.Order("parent_id ASC, sort ASC, created_at ASC").Find(&depts)
	return depts, result.Error
}

func (d *DepartmentDAO) GetTreeContext(ctx context.Context, status *int8) ([]localmodel.Department, error) {
	depts, err := d.GetAllContext(ctx, status)
	if err != nil {
		return nil, err
	}
	return buildDepartmentTree(depts, 0), nil
}

func buildDepartmentTree(depts []localmodel.Department, parentID uint) []localmodel.Department {
	var tree []localmodel.Department
	for i := range depts {
		if depts[i].ParentID == parentID {
			children := buildDepartmentTree(depts, depts[i].ID)
			if children == nil {
				depts[i].Children = []localmodel.Department{}
			} else {
				depts[i].Children = children
			}
			tree = append(tree, depts[i])
		}
	}
	return tree
}

func (d *DepartmentDAO) CreateContext(ctx context.Context, dept *localmodel.Department) error {
	return d.dbWithContext(ctx).Create(dept).Error
}

func (d *DepartmentDAO) UpdateContext(ctx context.Context, dept *localmodel.Department) error {
	return d.dbWithContext(ctx).Save(dept).Error
}

func (d *DepartmentDAO) DeleteContext(ctx context.Context, id uint) error {
	db := d.dbWithContext(ctx)

	var count int64
	if err := db.Model(&localmodel.Department{}).Where("parent_id = ?", id).Count(&count).Error; err != nil {
		return err
	}
	if count > 0 {
		return ErrDepartmentHasChildren
	}

	if err := db.Model(&localmodel.User{}).Where("department_id = ?", id).Count(&count).Error; err != nil {
		return err
	}
	if count > 0 {
		return ErrDepartmentHasUsers
	}

	return db.Delete(&localmodel.Department{}, id).Error
}

func (d *DepartmentDAO) GetChildrenIDsContext(ctx context.Context, parentID uint) ([]uint, error) {
	var ids []uint
	depts, err := d.GetAllContext(ctx, nil)
	if err != nil {
		return nil, err
	}
	collectChildrenIDs(depts, parentID, &ids)
	return ids, nil
}

func collectChildrenIDs(depts []localmodel.Department, parentID uint, ids *[]uint) {
	for _, dept := range depts {
		if dept.ParentID == parentID {
			*ids = append(*ids, dept.ID)
			collectChildrenIDs(depts, dept.ID, ids)
		}
	}
}

type departmentError string

func (e departmentError) Error() string { return string(e) }

const (
	ErrDepartmentHasChildren departmentError = "department has child departments"
	ErrDepartmentHasUsers    departmentError = "department has users"
)
