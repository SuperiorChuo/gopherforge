package system

import (
	"context"
	"errors"
	"testing"

	systemdao "github.com/go-admin-kit/services/identity/internal/dao/system"
	localmodel "github.com/go-admin-kit/services/identity/internal/model"
)

func TestAssembleOrgChartCountsAndDottedMembers(t *testing.T) {
	snap := &systemdao.OrgChartSnapshot{
		Departments: []localmodel.Department{
			{ID: 1, Name: "总部", Code: "hq", ParentID: 0, NodeType: localmodel.DeptNodeTypeCompany, Status: 1},
			{ID: 2, Name: "杜宝珠M3", Code: "exec-dbz", ParentID: 1, NodeType: localmodel.DeptNodeTypeExecutive, LeaderUserID: 10, Status: 1},
			{ID: 3, Name: "数智科技部", Code: "digital", ParentID: 2, NodeType: localmodel.DeptNodeTypeDept, Status: 1},
			{ID: 4, Name: "数科组", Code: "data-sci", ParentID: 3, NodeType: localmodel.DeptNodeTypeTeam, Status: 1},
			{ID: 5, Name: "元宇宙及标准化工作组", Code: "meta-wg", ParentID: 2, NodeType: localmodel.DeptNodeTypeVirtualGroup, Status: 1},
		},
		Posts: []localmodel.Post{
			{ID: 100, Name: "算法工程师", Code: "algo", Sort: 1},
		},
		Users: []localmodel.User{
			{ID: 10, Username: "dubaozhu", Nickname: "杜宝珠", DepartmentID: 2, JobLevel: "M3", EmploymentStatus: "active", Status: 1},
			{ID: 11, Username: "liuyue", Nickname: "刘跃", DepartmentID: 4, JobLevel: "P2", EmploymentStatus: "active", Status: 1, Posts: []localmodel.Post{{ID: 100, Name: "算法工程师"}}},
			{ID: 12, Username: "zhouyi", Nickname: "周仪", DepartmentID: 4, JobLevel: "P2", EmploymentStatus: "probation", OrgTags: localmodel.StringList{"star"}, Status: 1},
			{ID: 13, Username: "unassigned", Nickname: "未分配", DepartmentID: 0, Status: 1},
		},
		DottedMembers: []localmodel.UserDepartment{
			// 刘跃 实线在数科组(4)，虚线兼任元宇宙工作组(5)
			{ID: 1, UserID: 11, DepartmentID: 5, RelationType: localmodel.UserDeptRelationDotted, RoleTitle: "技术代表"},
			// 重复写成主部门的记录应被忽略，不重复渲染
			{ID: 2, UserID: 11, DepartmentID: 4, RelationType: localmodel.UserDeptRelationDotted},
		},
		Headcounts: []localmodel.DeptHeadcount{
			{ID: 1, DepartmentID: 4, PostID: 100, Title: "高级数据工程师", JobLevel: "P3", Status: localmodel.HeadcountStatusOpen},
			{ID: 2, DepartmentID: 4, PostID: 100, Title: "前端工程师", JobLevel: "P2", Status: localmodel.HeadcountStatusOffered, CandidateName: "王五"},
		},
	}

	res := AssembleOrgChart(snap)
	if len(res.Tree) != 1 {
		t.Fatalf("len(Tree) = %d, want 1", len(res.Tree))
	}
	root := res.Tree[0]
	// 实线人数应为 3（杜宝珠 + 刘跃 + 周仪），兼任不重复计入实线人数
	if root.TotalCount != 3 {
		t.Fatalf("root.TotalCount = %d, want 3", root.TotalCount)
	}
	if root.OpenHCCount != 1 || root.OfferedHCCount != 1 {
		t.Fatalf("root HC counts = (%d, %d), want (1, 1)", root.OpenHCCount, root.OfferedHCCount)
	}
	if res.Summary.SolidMembers != 3 || res.Summary.DottedMembers != 1 || res.Summary.ProbationMembers != 1 {
		t.Fatalf("unexpected summary: %+v", res.Summary)
	}
	if len(res.UnassignedMembers) != 1 || res.UnassignedMembers[0].UserID != 13 {
		t.Fatalf("unexpected unassigned members: %+v", res.UnassignedMembers)
	}

	execNode := root.Children[0]
	if execNode.LeaderMember == nil || execNode.LeaderMember.JobLevel != "M3" {
		t.Fatalf("execNode.LeaderMember = %+v, want M3 leader", execNode.LeaderMember)
	}
	var virtualGroup *OrgChartNode
	for i := range execNode.Children {
		if execNode.Children[i].ID == 5 {
			virtualGroup = &execNode.Children[i]
		}
	}
	if virtualGroup == nil {
		t.Fatal("missing virtual group node")
	}
	if virtualGroup.DirectCount != 0 || virtualGroup.DottedCount != 1 {
		t.Fatalf("virtualGroup counts = (direct=%d, dotted=%d), want (0, 1)", virtualGroup.DirectCount, virtualGroup.DottedCount)
	}
	if len(virtualGroup.Members) != 1 || virtualGroup.Members[0].RelationType != "dotted" || virtualGroup.Members[0].PrimaryDepartmentName != "数科组" {
		t.Fatalf("unexpected virtualGroup members: %+v", virtualGroup.Members)
	}
}

func TestDepartmentUpdateRejectsDescendantCycleAndInvalidNodeType(t *testing.T) {
	dept1 := &localmodel.Department{ID: 1, Name: "Root", Code: "r", ParentID: 0, NodeType: "dept", Status: 1}
	dept2 := &localmodel.Department{ID: 2, Name: "Child", Code: "c", ParentID: 1, NodeType: "dept", Status: 1}
	dao := &cycleDepartmentDAO{
		fakeDepartmentDAO: fakeDepartmentDAO{
			byID: map[uint]*localmodel.Department{1: dept1, 2: dept2},
		},
		childrenByID: map[uint][]uint{1: {2}},
	}
	svc := DepartmentService{deptDAO: dao}

	parentID := uint(2)
	if _, err := svc.UpdateContext(context.Background(), 1, UpdateDepartmentRequest{ParentID: &parentID}); !errors.Is(err, ErrDepartmentParentIsDescendant) {
		t.Fatalf("UpdateContext(descendant) err = %v, want ErrDepartmentParentIsDescendant", err)
	}
	if _, err := svc.UpdateContext(context.Background(), 1, UpdateDepartmentRequest{NodeType: "invalid_type"}); !errors.Is(err, ErrInvalidDepartmentNodeType) {
		t.Fatalf("UpdateContext(invalid node_type) err = %v, want ErrInvalidDepartmentNodeType", err)
	}
}

type cycleDepartmentDAO struct {
	fakeDepartmentDAO
	childrenByID map[uint][]uint
}

func (d *cycleDepartmentDAO) GetChildrenIDsContext(_ context.Context, parentID uint) ([]uint, error) {
	return d.childrenByID[parentID], nil
}
