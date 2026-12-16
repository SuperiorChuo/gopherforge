package system

import (
	"context"
	"errors"
	"testing"

	"github.com/glebarez/sqlite"
	localmodel "github.com/go-admin-kit/services/identity/internal/model"
	"github.com/go-admin-kit/services/shared/pkg/authz"
	"github.com/go-admin-kit/services/shared/pkg/dbscope"
	model "github.com/go-admin-kit/services/shared/pkg/model"
	"github.com/go-admin-kit/services/shared/pkg/pagination"
	"github.com/go-admin-kit/services/shared/pkg/tenant"
	"gorm.io/gorm"
)

func TestIdentitySystemDAOsFailClosedWithoutTenantAndIsolateTenants(t *testing.T) {
	// Missing/zero tenant on sqlmock must fail closed with zero SQL executed.
	mockDB, _ := setupSystemDAOTestDB(t)
	ctx := context.Background()
	pageReq := pagination.PageRequest{Page: 1, PageSize: 10}
	allScope := authz.UserDataScope{Scope: authz.DataScopeAll}

	assertRequired := func(name string, err error) {
		t.Helper()
		if !errors.Is(err, dbscope.ErrTenantRequired) {
			t.Fatalf("%s err = %v, want dbscope.ErrTenantRequired", name, err)
		}
	}

	deptMock := NewDepartmentDAO(mockDB)
	_, err := deptMock.GetByCodeContext(ctx, "eng")
	assertRequired("DepartmentDAO.GetByCodeContext", err)
	_, _, err = deptMock.GetListContext(ctx, pageReq, "", nil)
	assertRequired("DepartmentDAO.GetListContext", err)
	_, err = deptMock.GetAllContext(ctx, nil)
	assertRequired("DepartmentDAO.GetAllContext", err)

	postMock := NewPostDAO(mockDB)
	_, err = postMock.GetByCodeContext(ctx, "dev")
	assertRequired("PostDAO.GetByCodeContext", err)
	_, _, err = postMock.GetListContext(ctx, pageReq, "", nil)
	assertRequired("PostDAO.GetListContext", err)
	_, err = postMock.GetAllContext(ctx, nil)
	assertRequired("PostDAO.GetAllContext", err)

	roleMock := NewRoleDAO(mockDB)
	_, _, err = roleMock.GetRoleListContext(ctx, pageReq, "")
	assertRequired("RoleDAO.GetRoleListContext", err)
	_, err = roleMock.GetAllRolesContext(ctx)
	assertRequired("RoleDAO.GetAllRolesContext", err)

	userMock := NewUserDAO(mockDB)
	_, _, err = userMock.GetUserListContext(ctx, pageReq, "", nil, allScope)
	assertRequired("UserDAO.GetUserListContext", err)
	_, err = userMock.GetIdentitySummaryContext(ctx, allScope, true, true, true)
	assertRequired("UserDAO.GetIdentitySummaryContext", err)
	assertRequired("UserDAO.AssertRolesInTenantContext", userMock.AssertRolesInTenantContext(ctx, []uint{1}, 0))
	assertRequired("UserDAO.AssertPostsInTenantContext", userMock.AssertPostsInTenantContext(ctx, []uint{1}, 0))
	assertRequired("UserDAO.AssertDepartmentInTenantContext", userMock.AssertDepartmentInTenantContext(ctx, 1, 0))

	orgMock := NewOrgChartDAO(mockDB)
	_, err = orgMock.LoadSnapshotContext(ctx, nil, false)
	assertRequired("OrgChartDAO.LoadSnapshotContext", err)
	_, err = orgMock.GetUserInTenantContext(ctx, 1)
	assertRequired("OrgChartDAO.GetUserInTenantContext", err)
	_, err = orgMock.GetPostInTenantContext(ctx, 1)
	assertRequired("OrgChartDAO.GetPostInTenantContext", err)
	assertRequired("OrgChartDAO.UpsertDottedMemberContext", orgMock.UpsertDottedMemberContext(ctx, &localmodel.UserDepartment{UserID: 1, DepartmentID: 1}))
	assertRequired("OrgChartDAO.DeleteDottedMemberContext", orgMock.DeleteDottedMemberContext(ctx, 1, 1))
	_, err = orgMock.ListHeadcountsByDeptContext(ctx, 1)
	assertRequired("OrgChartDAO.ListHeadcountsByDeptContext", err)
	_, err = orgMock.GetHeadcountByIDContext(ctx, 1)
	assertRequired("OrgChartDAO.GetHeadcountByIDContext", err)
	assertRequired("OrgChartDAO.CreateHeadcountContext", orgMock.CreateHeadcountContext(ctx, &localmodel.DeptHeadcount{DepartmentID: 1}))
	assertRequired("OrgChartDAO.DeleteHeadcountContext", orgMock.DeleteHeadcountContext(ctx, 1))
	_, _, err = orgMock.CountActiveRefsForDeptDeleteContext(ctx, 1)
	assertRequired("OrgChartDAO.CountActiveRefsForDeptDeleteContext", err)
	assertRequired("OrgChartDAO.CleanupClosedHeadcountsForDeptContext", orgMock.CleanupClosedHeadcountsForDeptContext(ctx, 1))

	invMock := NewInviteDAO(mockDB)
	assertRequired("InviteDAO.CreateContext", invMock.CreateContext(ctx, &model.Invite{}))
	_, err = invMock.ListByTenantContext(ctx, 0)
	assertRequired("InviteDAO.ListByTenantContext", err)
	assertRequired("InviteDAO.RevokeContext", invMock.RevokeContext(ctx, 0, 1))
	_, err = invMock.RoleInTenantContext(ctx, 1, 0)
	assertRequired("InviteDAO.RoleInTenantContext", err)

	settingMock := NewTenantSettingDAO(mockDB)
	_, err = settingMock.GetByKeyContext(ctx, 0, "k")
	assertRequired("TenantSettingDAO.GetByKeyContext", err)
	assertRequired("TenantSettingDAO.UpsertContext", settingMock.UpsertContext(ctx, &model.TenantSetting{SettingKey: "k"}))
	assertRequired("TenantSettingDAO.DeleteContext", settingMock.DeleteContext(ctx, 0, "k"))
	_, err = settingMock.ListContext(ctx, 0)
	assertRequired("TenantSettingDAO.ListContext", err)

	// End-to-end sqlite isolation and explicit cross-tenant opt-in verification.
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(
		&localmodel.Department{},
		&localmodel.Post{},
		&localmodel.User{},
		&localmodel.UserDepartment{},
		&localmodel.DeptHeadcount{},
		&localmodel.UserPost{},
		&model.Role{},
		&model.RoleDataScopeDepartment{},
		&model.UserRole{},
		&model.Permission{},
		&model.Invite{},
		&model.TenantSetting{},
	); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	deptDAO := NewDepartmentDAO(db)
	postDAO := NewPostDAO(db)
	roleDAO := NewRoleDAO(db)
	userDAO := NewUserDAO(db)
	orgDAO := NewOrgChartDAO(db)

	d1 := &localmodel.Department{TenantID: 1, Name: "T1 Eng", Code: "eng", Status: 1}
	d2 := &localmodel.Department{TenantID: 2, Name: "T2 Eng", Code: "eng", Status: 1}
	if err := db.Create(d1).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(d2).Error; err != nil {
		t.Fatal(err)
	}
	p1 := &localmodel.Post{TenantID: 1, Name: "T1 Dev", Code: "dev", Status: 1}
	p2 := &localmodel.Post{TenantID: 2, Name: "T2 Dev", Code: "dev", Status: 1}
	if err := db.Create(p1).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(p2).Error; err != nil {
		t.Fatal(err)
	}
	r1 := &model.Role{TenantID: 1, Name: "T1 Admin", Code: "admin"}
	r2 := &model.Role{TenantID: 2, Name: "T2 Admin", Code: "admin"}
	if err := db.Create(r1).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(r2).Error; err != nil {
		t.Fatal(err)
	}
	u1 := &localmodel.User{TenantID: 1, Username: "u1", Password: "x", Status: 1, DepartmentID: d1.ID}
	u2 := &localmodel.User{TenantID: 2, Username: "u2", Password: "x", Status: 1, DepartmentID: d2.ID}
	if err := db.Create(u1).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(u2).Error; err != nil {
		t.Fatal(err)
	}

	t1Ctx := tenant.WithContext(ctx, 1)
	t2Ctx := tenant.WithContext(ctx, 2)

	t2Depts, err := deptDAO.GetAllContext(t2Ctx, nil)
	if err != nil || len(t2Depts) != 1 || t2Depts[0].TenantID != 2 {
		t.Fatalf("DepartmentDAO.GetAllContext(t2) = (%+v, %v), want 1 tenant-2 dept", t2Depts, err)
	}
	t2Posts, err := postDAO.GetAllContext(t2Ctx, nil)
	if err != nil || len(t2Posts) != 1 || t2Posts[0].TenantID != 2 {
		t.Fatalf("PostDAO.GetAllContext(t2) = (%+v, %v), want 1 tenant-2 post", t2Posts, err)
	}
	t2Roles, err := roleDAO.GetAllRolesContext(t2Ctx)
	if err != nil || len(t2Roles) != 1 || t2Roles[0].TenantID != 2 {
		t.Fatalf("RoleDAO.GetAllRolesContext(t2) = (%+v, %v), want 1 tenant-2 role", t2Roles, err)
	}
	t1Summary, err := userDAO.GetIdentitySummaryContext(t1Ctx, allScope, true, true, true)
	if err != nil || t1Summary.Users != 1 || t1Summary.Roles != 1 {
		t.Fatalf("GetIdentitySummaryContext(t1) = (%+v, %v), want 1/1", t1Summary, err)
	}
	t2Snap, err := orgDAO.LoadSnapshotContext(t2Ctx, nil, true)
	if err != nil || len(t2Snap.Departments) != 1 || len(t2Snap.Users) != 1 || t2Snap.Users[0].TenantID != 2 {
		t.Fatalf("LoadSnapshotContext(t2) = (%+v, %v), want only tenant 2", t2Snap, err)
	}

	// Explicit cross-tenant context sees both tenants cleanly.
	crossCtx := dbscope.WithCrossTenant(ctx)
	allDepts, err := deptDAO.GetAllContext(crossCtx, nil)
	if err != nil || len(allDepts) != 2 {
		t.Fatalf("DepartmentDAO.GetAllContext(crossTenant) = (%d, %v), want 2", len(allDepts), err)
	}
	allSummary, err := userDAO.GetIdentitySummaryContext(crossCtx, allScope, true, true, true)
	if err != nil || allSummary.Users != 2 || allSummary.Roles != 2 {
		t.Fatalf("GetIdentitySummaryContext(crossTenant) = (%+v, %v), want 2/2", allSummary, err)
	}
}
