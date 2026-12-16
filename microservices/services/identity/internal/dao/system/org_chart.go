package system

import (
	"context"
	"errors"

	localmodel "github.com/go-admin-kit/services/identity/internal/model"
	"github.com/go-admin-kit/services/shared/pkg/dbscope"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	MaxOrgChartDepartments   = 2000
	MaxOrgChartUsers         = 5000
	MaxOrgChartDottedMembers = 5000
	MaxOrgChartHeadcounts    = 2000
	MaxOrgChartPosts         = 1000
)

// OrgChartSnapshot holds bounded tenant-scoped organization chart source rows.
type OrgChartSnapshot struct {
	Departments   []localmodel.Department
	Users         []localmodel.User
	DottedMembers []localmodel.UserDepartment
	Headcounts    []localmodel.DeptHeadcount
	Posts         []localmodel.Post
	Truncated     bool
}

// OrgChartDAO manages bounded org-chart reads plus secondary memberships and headcount slots.
type OrgChartDAO struct {
	db *gorm.DB
}

func NewOrgChartDAO(db *gorm.DB) *OrgChartDAO {
	return &OrgChartDAO{db: db}
}

func (d *OrgChartDAO) dbWithContext(ctx context.Context) *gorm.DB {
	if ctx == nil {
		ctx = context.Background()
	}
	return d.db.WithContext(ctx)
}

func (d *OrgChartDAO) scopedDB(ctx context.Context) (*gorm.DB, uint, bool, error) {
	tid, crossTenant, err := requireTenantScope(ctx)
	if err != nil {
		return nil, 0, false, err
	}
	if crossTenant {
		return dbscope.System(d.dbWithContext(ctx)), 0, true, nil
	}
	return dbscope.Tenant(d.dbWithContext(ctx), uint64(tid)), tid, false, nil
}

func (d *OrgChartDAO) LoadSnapshotContext(ctx context.Context, status *int8, includeDisabledUsers bool) (*OrgChartSnapshot, error) {
	db, tid, crossTenant, err := d.scopedDB(ctx)
	if err != nil {
		return nil, err
	}
	snap := &OrgChartSnapshot{}

	deptQ := db.Model(&localmodel.Department{})
	if !crossTenant {
		deptQ = deptQ.Where("tenant_id = ?", tid)
	}
	if status != nil {
		deptQ = deptQ.Where("status = ?", *status)
	}
	if err := deptQ.Order("parent_id ASC, sort ASC, id ASC").Limit(MaxOrgChartDepartments + 1).Find(&snap.Departments).Error; err != nil {
		return nil, err
	}
	if len(snap.Departments) > MaxOrgChartDepartments {
		snap.Departments = snap.Departments[:MaxOrgChartDepartments]
		snap.Truncated = true
	}

	userQ := db.Model(&localmodel.User{}).Preload("Posts")
	if !crossTenant {
		userQ = userQ.Where("tenant_id = ?", tid)
	}
	if !includeDisabledUsers {
		userQ = userQ.Where("status = ?", 1)
	}
	if err := userQ.Order("id ASC").Limit(MaxOrgChartUsers + 1).Find(&snap.Users).Error; err != nil {
		return nil, err
	}
	if len(snap.Users) > MaxOrgChartUsers {
		snap.Users = snap.Users[:MaxOrgChartUsers]
		snap.Truncated = true
	}

	dottedQ := db.Model(&localmodel.UserDepartment{})
	if !crossTenant {
		dottedQ = dottedQ.Where("tenant_id = ?", tid)
	}
	if err := dottedQ.Order("department_id ASC, sort ASC, id ASC").Limit(MaxOrgChartDottedMembers + 1).Find(&snap.DottedMembers).Error; err != nil {
		return nil, err
	}
	if len(snap.DottedMembers) > MaxOrgChartDottedMembers {
		snap.DottedMembers = snap.DottedMembers[:MaxOrgChartDottedMembers]
		snap.Truncated = true
	}

	hcQ := db.Model(&localmodel.DeptHeadcount{})
	if !crossTenant {
		hcQ = hcQ.Where("tenant_id = ?", tid)
	}
	if err := hcQ.Order("department_id ASC, sort ASC, id ASC").Limit(MaxOrgChartHeadcounts + 1).Find(&snap.Headcounts).Error; err != nil {
		return nil, err
	}
	if len(snap.Headcounts) > MaxOrgChartHeadcounts {
		snap.Headcounts = snap.Headcounts[:MaxOrgChartHeadcounts]
		snap.Truncated = true
	}

	postQ := db.Model(&localmodel.Post{})
	if !crossTenant {
		postQ = postQ.Where("tenant_id = ?", tid)
	}
	if err := postQ.Order("sort ASC, id ASC").Limit(MaxOrgChartPosts).Find(&snap.Posts).Error; err != nil {
		return nil, err
	}

	return snap, nil
}

func (d *OrgChartDAO) GetUserInTenantContext(ctx context.Context, userID uint) (*localmodel.User, error) {
	db, tid, crossTenant, err := d.scopedDB(ctx)
	if err != nil {
		return nil, err
	}
	var user localmodel.User
	q := db.Where("id = ?", userID)
	if !crossTenant {
		q = q.Where("tenant_id = ?", tid)
	}
	if err := q.First(&user).Error; err != nil {
		return nil, err
	}
	return &user, nil
}

func (d *OrgChartDAO) GetPostInTenantContext(ctx context.Context, postID uint) (*localmodel.Post, error) {
	db, tid, crossTenant, err := d.scopedDB(ctx)
	if err != nil {
		return nil, err
	}
	var post localmodel.Post
	q := db.Where("id = ?", postID)
	if !crossTenant {
		q = q.Where("tenant_id = ?", tid)
	}
	if err := q.First(&post).Error; err != nil {
		return nil, err
	}
	return &post, nil
}

func (d *OrgChartDAO) UpsertDottedMemberContext(ctx context.Context, rec *localmodel.UserDepartment) error {
	if rec == nil || rec.TenantID == 0 {
		return dbscope.ErrTenantRequired
	}
	return dbscope.Tenant(d.dbWithContext(ctx), uint64(rec.TenantID)).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "tenant_id"}, {Name: "user_id"}, {Name: "department_id"}},
		DoUpdates: clause.AssignmentColumns([]string{"relation_type", "role_title", "sort", "updated_at"}),
	}).Create(rec).Error
}

func (d *OrgChartDAO) DeleteDottedMemberContext(ctx context.Context, deptID, userID uint) error {
	db, tid, crossTenant, err := d.scopedDB(ctx)
	if err != nil {
		return err
	}
	q := db.Where("department_id = ? AND user_id = ?", deptID, userID)
	if !crossTenant {
		q = q.Where("tenant_id = ?", tid)
	}
	res := q.Delete(&localmodel.UserDepartment{})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

func (d *OrgChartDAO) ListHeadcountsByDeptContext(ctx context.Context, deptID uint) ([]localmodel.DeptHeadcount, error) {
	db, tid, crossTenant, err := d.scopedDB(ctx)
	if err != nil {
		return nil, err
	}
	var list []localmodel.DeptHeadcount
	q := db.Where("department_id = ?", deptID)
	if !crossTenant {
		q = q.Where("tenant_id = ?", tid)
	}
	err = q.Order("sort ASC, id ASC").Limit(MaxOrgChartHeadcounts).Find(&list).Error
	return list, err
}

func (d *OrgChartDAO) GetHeadcountByIDContext(ctx context.Context, hcID uint) (*localmodel.DeptHeadcount, error) {
	db, tid, crossTenant, err := d.scopedDB(ctx)
	if err != nil {
		return nil, err
	}
	var hc localmodel.DeptHeadcount
	q := db.Where("id = ?", hcID)
	if !crossTenant {
		q = q.Where("tenant_id = ?", tid)
	}
	if err := q.First(&hc).Error; err != nil {
		return nil, err
	}
	return &hc, nil
}

func (d *OrgChartDAO) CreateHeadcountContext(ctx context.Context, hc *localmodel.DeptHeadcount) error {
	if hc == nil || hc.TenantID == 0 {
		return dbscope.ErrTenantRequired
	}
	return dbscope.Tenant(d.dbWithContext(ctx), uint64(hc.TenantID)).Create(hc).Error
}

func (d *OrgChartDAO) UpdateHeadcountContext(ctx context.Context, hc *localmodel.DeptHeadcount) error {
	if hc == nil || hc.TenantID == 0 {
		return dbscope.ErrTenantRequired
	}
	return dbscope.Tenant(d.dbWithContext(ctx), uint64(hc.TenantID)).Save(hc).Error
}

func (d *OrgChartDAO) DeleteHeadcountContext(ctx context.Context, hcID uint) error {
	db, tid, crossTenant, err := d.scopedDB(ctx)
	if err != nil {
		return err
	}
	q := db.Where("id = ?", hcID)
	if !crossTenant {
		q = q.Where("tenant_id = ?", tid)
	}
	res := q.Delete(&localmodel.DeptHeadcount{})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

func (d *OrgChartDAO) CountActiveRefsForDeptDeleteContext(ctx context.Context, deptID uint) (dotted int64, openHC int64, err error) {
	db, tid, crossTenant, err := d.scopedDB(ctx)
	if err != nil {
		return 0, 0, err
	}

	dq := db.Model(&localmodel.UserDepartment{}).Where("department_id = ?", deptID)
	if !crossTenant {
		dq = dq.Where("tenant_id = ?", tid)
	}
	if err = dq.Count(&dotted).Error; err != nil {
		return 0, 0, err
	}

	hq := db.Model(&localmodel.DeptHeadcount{}).Where("department_id = ? AND status IN ?", deptID, []string{
		localmodel.HeadcountStatusOpen,
		localmodel.HeadcountStatusOffered,
	})
	if !crossTenant {
		hq = hq.Where("tenant_id = ?", tid)
	}
	if err = hq.Count(&openHC).Error; err != nil {
		return 0, 0, err
	}
	return dotted, openHC, nil
}

// CleanupClosedHeadcountsForDeptContext deletes closed/filled historical HC records when a dept is deleted.
func (d *OrgChartDAO) CleanupClosedHeadcountsForDeptContext(ctx context.Context, deptID uint) error {
	db, tid, crossTenant, err := d.scopedDB(ctx)
	if err != nil {
		return err
	}
	q := db.Where("department_id = ?", deptID)
	if !crossTenant {
		q = q.Where("tenant_id = ?", tid)
	}
	err = q.Delete(&localmodel.DeptHeadcount{}).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil
	}
	return err
}
