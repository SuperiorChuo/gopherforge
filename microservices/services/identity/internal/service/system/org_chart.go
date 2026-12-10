package system

import (
	"context"
	"errors"
	"sort"
	"strconv"
	"strings"

	systemdao "github.com/go-admin-kit/services/identity/internal/dao/system"
	localmodel "github.com/go-admin-kit/services/identity/internal/model"
	"github.com/go-admin-kit/services/shared/pkg/tenant"
	"gorm.io/gorm"
)

type orgChartDAO interface {
	LoadSnapshotContext(ctx context.Context, status *int8, includeDisabledUsers bool) (*systemdao.OrgChartSnapshot, error)
	GetUserInTenantContext(ctx context.Context, userID uint) (*localmodel.User, error)
	GetPostInTenantContext(ctx context.Context, postID uint) (*localmodel.Post, error)
	UpsertDottedMemberContext(ctx context.Context, rec *localmodel.UserDepartment) error
	DeleteDottedMemberContext(ctx context.Context, deptID, userID uint) error
	ListHeadcountsByDeptContext(ctx context.Context, deptID uint) ([]localmodel.DeptHeadcount, error)
	GetHeadcountByIDContext(ctx context.Context, hcID uint) (*localmodel.DeptHeadcount, error)
	CreateHeadcountContext(ctx context.Context, hc *localmodel.DeptHeadcount) error
	UpdateHeadcountContext(ctx context.Context, hc *localmodel.DeptHeadcount) error
	DeleteHeadcountContext(ctx context.Context, hcID uint) error
	CountActiveRefsForDeptDeleteContext(ctx context.Context, deptID uint) (dotted int64, openHC int64, err error)
	CleanupClosedHeadcountsForDeptContext(ctx context.Context, deptID uint) error
}

var (
	ErrDepartmentParentIsDescendant   = errors.New("parent department cannot be a descendant of this department")
	ErrInvalidDepartmentNodeType      = errors.New("invalid department node type")
	ErrInvalidUserDeptRelation        = errors.New("invalid secondary department relation type")
	ErrDottedMemberAlreadyPrimary     = errors.New("user already belongs to this department as primary")
	ErrDottedMemberNotFound           = errors.New("secondary department membership not found")
	ErrInvalidHeadcountStatus         = errors.New("invalid headcount status")
	ErrHeadcountNotFound              = errors.New("headcount slot not found")
	ErrDepartmentHasDottedMembers     = errors.New("department still has dotted-line or part-time members")
	ErrDepartmentHasActiveHeadcounts  = errors.New("department still has open or offered headcount slots")
	ErrInvalidEmploymentStatus        = errors.New("invalid employment status")
)

// OrgChartMember represents a user rendered inside an org-chart department node.
type OrgChartMember struct {
	UserID                uint     `json:"user_id"`
	Username              string   `json:"username"`
	Nickname              string   `json:"nickname"`
	Avatar                string   `json:"avatar,omitempty"`
	Email                 string   `json:"email,omitempty"`
	Phone                 string   `json:"phone,omitempty"`
	JobLevel              string   `json:"job_level"`
	EmploymentStatus      string   `json:"employment_status"`
	OrgTags               []string `json:"org_tags"`
	Status                int8     `json:"status"`
	PrimaryPostID         uint     `json:"primary_post_id"`
	PrimaryPostName       string   `json:"primary_post_name"`
	PostNames             []string `json:"post_names"`
	RelationType          string   `json:"relation_type"` // primary | dotted | part_time
	RoleTitle             string   `json:"role_title,omitempty"`
	PrimaryDepartmentID   uint     `json:"primary_department_id"`
	PrimaryDepartmentName string   `json:"primary_department_name,omitempty"`
	IsLeader              bool     `json:"is_leader"`
	Sort                  int      `json:"sort"`
}

// OrgChartHeadcount represents an open/offered/filled/closed HC slot inside a department.
type OrgChartHeadcount struct {
	ID            uint   `json:"id"`
	DepartmentID  uint   `json:"department_id"`
	PostID        uint   `json:"post_id"`
	PostName      string `json:"post_name"`
	Title         string `json:"title"`
	JobLevel      string `json:"job_level"`
	Status        string `json:"status"`
	CandidateName string `json:"candidate_name"`
	Remark        string `json:"remark"`
	Sort          int    `json:"sort"`
}

// OrgChartNode is a recursive department node enriched with leader, members, HC slots, and counts.
type OrgChartNode struct {
	ID             uint                `json:"id"`
	Name           string              `json:"name"`
	Code           string              `json:"code"`
	ParentID       uint                `json:"parent_id"`
	NodeType       string              `json:"node_type"`
	Leader         string              `json:"leader"`
	LeaderUserID   uint64              `json:"leader_user_id"`
	Phone          string              `json:"phone"`
	Email          string              `json:"email"`
	Sort           int                 `json:"sort"`
	Status         int8                `json:"status"`
	LeaderMember   *OrgChartMember     `json:"leader_member,omitempty"`
	Members        []OrgChartMember    `json:"members"`
	Headcounts     []OrgChartHeadcount `json:"headcounts"`
	DirectCount    int                 `json:"direct_count"`
	TotalCount     int                 `json:"total_count"`
	DottedCount    int                 `json:"dotted_count"`
	OpenHCCount    int                 `json:"open_hc_count"`
	OfferedHCCount int                 `json:"offered_hc_count"`
	Children       []OrgChartNode      `json:"children"`
}

// OrgChartSummary summarizes top-level HR org-chart metrics.
type OrgChartSummary struct {
	Departments      int `json:"departments"`
	SolidMembers     int `json:"solid_members"`
	DottedMembers    int `json:"dotted_members"`
	ProbationMembers int `json:"probation_members"`
	OpenHeadcounts   int `json:"open_headcounts"`
	OfferedHeadcounts int `json:"offered_headcounts"`
}

// OrgChartResponse is returned by GET /api/v1/departments/org-chart.
type OrgChartResponse struct {
	Tree              []OrgChartNode   `json:"tree"`
	UnassignedMembers []OrgChartMember `json:"unassigned_members"`
	Summary           OrgChartSummary  `json:"summary"`
	Truncated         bool             `json:"truncated"`
}

type UpsertDottedMemberRequest struct {
	UserID       uint   `json:"user_id" binding:"required"`
	RelationType string `json:"relation_type"`
	RoleTitle    string `json:"role_title"`
	Sort         int    `json:"sort"`
}

type CreateHeadcountRequest struct {
	PostID        uint   `json:"post_id"`
	Title         string `json:"title" binding:"required"`
	JobLevel      string `json:"job_level"`
	Status        string `json:"status"`
	CandidateName string `json:"candidate_name"`
	Remark        string `json:"remark"`
	Sort          int    `json:"sort"`
}

type UpdateHeadcountRequest struct {
	PostID        *uint   `json:"post_id"`
	Title         *string `json:"title"`
	JobLevel      *string `json:"job_level"`
	Status        *string `json:"status"`
	CandidateName *string `json:"candidate_name"`
	Remark        *string `json:"remark"`
	Sort          *int    `json:"sort"`
}

func (s *DepartmentService) GetOrgChartContext(ctx context.Context, status *int8, includeDisabledUsers bool) (*OrgChartResponse, error) {
	if s.orgDAO == nil {
		return &OrgChartResponse{
			Tree:              []OrgChartNode{},
			UnassignedMembers: []OrgChartMember{},
		}, nil
	}
	snap, err := s.orgDAO.LoadSnapshotContext(ctx, status, includeDisabledUsers)
	if err != nil {
		return nil, err
	}
	return AssembleOrgChart(snap), nil
}

// AssembleOrgChart builds the enriched hierarchical org chart and aggregates headcounts.
func AssembleOrgChart(snap *systemdao.OrgChartSnapshot) *OrgChartResponse {
	if snap == nil {
		return &OrgChartResponse{
			Tree:              []OrgChartNode{},
			UnassignedMembers: []OrgChartMember{},
		}
	}

	deptByID := make(map[uint]localmodel.Department, len(snap.Departments))
	childrenByParent := make(map[uint][]localmodel.Department, len(snap.Departments))
	for _, d := range snap.Departments {
		if d.NodeType == "" {
			d.NodeType = localmodel.DeptNodeTypeDept
		}
		deptByID[d.ID] = d
		childrenByParent[d.ParentID] = append(childrenByParent[d.ParentID], d)
	}

	postNameByID := make(map[uint]string, len(snap.Posts))
	for _, p := range snap.Posts {
		postNameByID[p.ID] = p.Name
	}

	userByID := make(map[uint]localmodel.User, len(snap.Users))
	primaryMembersByDept := make(map[uint][]OrgChartMember)
	unassigned := make([]OrgChartMember, 0)
	summary := OrgChartSummary{
		Departments: len(snap.Departments),
	}

	toMember := func(u localmodel.User, relationType, roleTitle string, sortOrder int) OrgChartMember {
		empStatus := u.EmploymentStatus
		if empStatus == "" {
			empStatus = localmodel.EmploymentStatusActive
		}
		tags := []string{}
		if len(u.OrgTags) > 0 {
			tags = append(tags, u.OrgTags...)
		}
		postNames := make([]string, 0, len(u.Posts))
		var primaryPostID uint
		var primaryPostName string
		if len(u.Posts) > 0 {
			postsCopy := append([]localmodel.Post(nil), u.Posts...)
			sort.Slice(postsCopy, func(i, j int) bool {
				if postsCopy[i].Sort != postsCopy[j].Sort {
					return postsCopy[i].Sort < postsCopy[j].Sort
				}
				return postsCopy[i].ID < postsCopy[j].ID
			})
			primaryPostID = postsCopy[0].ID
			primaryPostName = postsCopy[0].Name
			for _, p := range postsCopy {
				postNames = append(postNames, p.Name)
			}
		}
		primaryDeptName := ""
		if pd, ok := deptByID[u.DepartmentID]; ok {
			primaryDeptName = pd.Name
		}
		return OrgChartMember{
			UserID:                u.ID,
			Username:              u.Username,
			Nickname:              u.Nickname,
			Avatar:                u.Avatar,
			Email:                 u.Email,
			Phone:                 u.Phone,
			JobLevel:              strings.TrimSpace(u.JobLevel),
			EmploymentStatus:      empStatus,
			OrgTags:               tags,
			Status:                u.Status,
			PrimaryPostID:         primaryPostID,
			PrimaryPostName:       primaryPostName,
			PostNames:             postNames,
			RelationType:          relationType,
			RoleTitle:             roleTitle,
			PrimaryDepartmentID:   u.DepartmentID,
			PrimaryDepartmentName: primaryDeptName,
			Sort:                  sortOrder,
		}
	}

	for _, u := range snap.Users {
		userByID[u.ID] = u
		m := toMember(u, "primary", "", 0)
		if u.DepartmentID > 0 {
			if _, ok := deptByID[u.DepartmentID]; ok {
				primaryMembersByDept[u.DepartmentID] = append(primaryMembersByDept[u.DepartmentID], m)
				summary.SolidMembers++
				if m.EmploymentStatus == localmodel.EmploymentStatusProbation {
					summary.ProbationMembers++
				}
				continue
			}
		}
		unassigned = append(unassigned, m)
	}

	dottedByDept := make(map[uint][]OrgChartMember)
	for _, rel := range snap.DottedMembers {
		u, ok := userByID[rel.UserID]
		if !ok {
			continue
		}
		if _, deptOK := deptByID[rel.DepartmentID]; !deptOK {
			continue
		}
		if u.DepartmentID == rel.DepartmentID {
			continue
		}
		relType := rel.RelationType
		if !localmodel.IsValidUserDeptRelation(relType) {
			relType = localmodel.UserDeptRelationDotted
		}
		dottedByDept[rel.DepartmentID] = append(dottedByDept[rel.DepartmentID], toMember(u, relType, rel.RoleTitle, rel.Sort))
		summary.DottedMembers++
	}

	hcByDept := make(map[uint][]OrgChartHeadcount)
	for _, hc := range snap.Headcounts {
		if _, deptOK := deptByID[hc.DepartmentID]; !deptOK {
			continue
		}
		item := OrgChartHeadcount{
			ID:            hc.ID,
			DepartmentID:  hc.DepartmentID,
			PostID:        hc.PostID,
			PostName:      postNameByID[hc.PostID],
			Title:         hc.Title,
			JobLevel:      strings.TrimSpace(hc.JobLevel),
			Status:        hc.Status,
			CandidateName: hc.CandidateName,
			Remark:        hc.Remark,
			Sort:          hc.Sort,
		}
		hcByDept[hc.DepartmentID] = append(hcByDept[hc.DepartmentID], item)
		if hc.Status == localmodel.HeadcountStatusOpen {
			summary.OpenHeadcounts++
		} else if hc.Status == localmodel.HeadcountStatusOffered {
			summary.OfferedHeadcounts++
		}
	}

	visited := make(map[uint]bool, len(snap.Departments))
	var buildNode func(dept localmodel.Department) OrgChartNode
	buildNode = func(dept localmodel.Department) OrgChartNode {
		visited[dept.ID] = true

		node := OrgChartNode{
			ID:           dept.ID,
			Name:         dept.Name,
			Code:         dept.Code,
			ParentID:     dept.ParentID,
			NodeType:     dept.NodeType,
			Leader:       dept.Leader,
			LeaderUserID: dept.LeaderUserID,
			Phone:        dept.Phone,
			Email:        dept.Email,
			Sort:         dept.Sort,
			Status:       dept.Status,
			Members:      []OrgChartMember{},
			Headcounts:   []OrgChartHeadcount{},
			Children:     []OrgChartNode{},
		}

		if dept.LeaderUserID > 0 {
			if leaderUser, ok := userByID[uint(dept.LeaderUserID)]; ok {
				lm := toMember(leaderUser, "primary", "", -1)
				lm.IsLeader = true
				node.LeaderMember = &lm
			}
		}

		primaryList := append([]OrgChartMember(nil), primaryMembersByDept[dept.ID]...)
		for i := range primaryList {
			if dept.LeaderUserID > 0 && primaryList[i].UserID == uint(dept.LeaderUserID) {
				primaryList[i].IsLeader = true
			}
		}
		dottedList := append([]OrgChartMember(nil), dottedByDept[dept.ID]...)
		for i := range dottedList {
			if dept.LeaderUserID > 0 && dottedList[i].UserID == uint(dept.LeaderUserID) {
				dottedList[i].IsLeader = true
			}
		}

		allMembers := make([]OrgChartMember, 0, len(primaryList)+len(dottedList))
		allMembers = append(allMembers, primaryList...)
		allMembers = append(allMembers, dottedList...)
		sortOrgChartMembers(allMembers)
		node.Members = allMembers
		node.DirectCount = len(primaryList)
		node.DottedCount = len(dottedList)

		hcs := append([]OrgChartHeadcount(nil), hcByDept[dept.ID]...)
		node.Headcounts = hcs
		for _, hc := range hcs {
			if hc.Status == localmodel.HeadcountStatusOpen {
				node.OpenHCCount++
			} else if hc.Status == localmodel.HeadcountStatusOffered {
				node.OfferedHCCount++
			}
		}

		// Recursive children
		kids := childrenByParent[dept.ID]
		node.TotalCount = node.DirectCount
		for _, childDept := range kids {
			if visited[childDept.ID] {
				continue
			}
			childNode := buildNode(childDept)
			node.TotalCount += childNode.TotalCount
			node.OpenHCCount += childNode.OpenHCCount
			node.OfferedHCCount += childNode.OfferedHCCount
			node.Children = append(node.Children, childNode)
		}

		return node
	}

	// Build roots: parent_id == 0 or parent missing from filtered department set.
	roots := make([]OrgChartNode, 0)
	for _, d := range snap.Departments {
		if d.ParentID == 0 {
			if !visited[d.ID] {
				roots = append(roots, buildNode(d))
			}
		} else if _, hasParent := deptByID[d.ParentID]; !hasParent {
			if !visited[d.ID] {
				roots = append(roots, buildNode(d))
			}
		}
	}
	// Safety pass for any disconnected cycles in legacy data.
	for _, d := range snap.Departments {
		if !visited[d.ID] {
			roots = append(roots, buildNode(d))
		}
	}

	sortOrgChartMembers(unassigned)

	return &OrgChartResponse{
		Tree:              roots,
		UnassignedMembers: unassigned,
		Summary:           summary,
		Truncated:         snap.Truncated,
	}
}

// jobLevelWeight ranks management levels (M) ahead of specialist levels (P), higher numbers first.
func jobLevelWeight(level string) int {
	l := strings.ToUpper(strings.TrimSpace(level))
	if len(l) < 2 {
		return 0
	}
	n, err := strconv.Atoi(l[1:])
	if err != nil {
		return 0
	}
	switch l[0] {
	case 'M':
		return 1000 + n
	case 'P':
		return 500 + n
	default:
		return 100 + n
	}
}

func sortOrgChartMembers(list []OrgChartMember) {
	sort.SliceStable(list, func(i, j int) bool {
		a, b := list[i], list[j]
		if a.IsLeader != b.IsLeader {
			return a.IsLeader
		}
		aPrimary := a.RelationType == "primary"
		bPrimary := b.RelationType == "primary"
		if aPrimary != bPrimary {
			return aPrimary
		}
		if a.Sort != b.Sort {
			return a.Sort < b.Sort
		}
		aw, bw := jobLevelWeight(a.JobLevel), jobLevelWeight(b.JobLevel)
		if aw != bw {
			return aw > bw
		}
		return a.UserID < b.UserID
	})
}

func (s *DepartmentService) UpsertDottedMemberContext(ctx context.Context, deptID uint, req UpsertDottedMemberRequest) (*localmodel.UserDepartment, error) {
	if s.orgDAO == nil {
		return nil, errors.New("org chart store is not configured")
	}
	dept, err := s.dao().GetByIDContext(ctx, deptID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrDepartmentNotFound
		}
		return nil, err
	}
	if err := assertSameTenant(ctx, dept.TenantID); err != nil {
		return nil, ErrDepartmentNotFound
	}

	user, err := s.orgDAO.GetUserInTenantContext(ctx, req.UserID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrUserNotFound
		}
		return nil, err
	}
	if user.DepartmentID == deptID {
		return nil, ErrDottedMemberAlreadyPrimary
	}

	relType := strings.TrimSpace(req.RelationType)
	if relType == "" {
		relType = localmodel.UserDeptRelationDotted
	}
	if !localmodel.IsValidUserDeptRelation(relType) {
		return nil, ErrInvalidUserDeptRelation
	}

	rec := &localmodel.UserDepartment{
		TenantID:     tenant.Normalize(tenant.FromContext(ctx)),
		UserID:       req.UserID,
		DepartmentID: deptID,
		RelationType: relType,
		RoleTitle:    strings.TrimSpace(req.RoleTitle),
		Sort:         req.Sort,
	}
	if err := s.orgDAO.UpsertDottedMemberContext(ctx, rec); err != nil {
		return nil, err
	}
	return rec, nil
}

func (s *DepartmentService) DeleteDottedMemberContext(ctx context.Context, deptID, userID uint) error {
	if s.orgDAO == nil {
		return errors.New("org chart store is not configured")
	}
	if err := s.orgDAO.DeleteDottedMemberContext(ctx, deptID, userID); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrDottedMemberNotFound
		}
		return err
	}
	return nil
}

func (s *DepartmentService) ListHeadcountsContext(ctx context.Context, deptID uint) ([]localmodel.DeptHeadcount, error) {
	if s.orgDAO == nil {
		return []localmodel.DeptHeadcount{}, nil
	}
	dept, err := s.dao().GetByIDContext(ctx, deptID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrDepartmentNotFound
		}
		return nil, err
	}
	if err := assertSameTenant(ctx, dept.TenantID); err != nil {
		return nil, ErrDepartmentNotFound
	}
	return s.orgDAO.ListHeadcountsByDeptContext(ctx, deptID)
}

func (s *DepartmentService) CreateHeadcountContext(ctx context.Context, deptID uint, req CreateHeadcountRequest) (*localmodel.DeptHeadcount, error) {
	if s.orgDAO == nil {
		return nil, errors.New("org chart store is not configured")
	}
	dept, err := s.dao().GetByIDContext(ctx, deptID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrDepartmentNotFound
		}
		return nil, err
	}
	if err := assertSameTenant(ctx, dept.TenantID); err != nil {
		return nil, ErrDepartmentNotFound
	}
	if req.PostID > 0 {
		if _, err := s.orgDAO.GetPostInTenantContext(ctx, req.PostID); err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, ErrPostNotInTenant
			}
			return nil, err
		}
	}
	status := strings.TrimSpace(req.Status)
	if status == "" {
		status = localmodel.HeadcountStatusOpen
	}
	if !localmodel.IsValidHeadcountStatus(status) {
		return nil, ErrInvalidHeadcountStatus
	}

	hc := &localmodel.DeptHeadcount{
		TenantID:      tenant.Normalize(tenant.FromContext(ctx)),
		DepartmentID:  deptID,
		PostID:        req.PostID,
		Title:         strings.TrimSpace(req.Title),
		JobLevel:      strings.TrimSpace(req.JobLevel),
		Status:        status,
		CandidateName: strings.TrimSpace(req.CandidateName),
		Remark:        strings.TrimSpace(req.Remark),
		Sort:          req.Sort,
	}
	if err := s.orgDAO.CreateHeadcountContext(ctx, hc); err != nil {
		return nil, err
	}
	return hc, nil
}

func (s *DepartmentService) UpdateHeadcountContext(ctx context.Context, deptID, hcID uint, req UpdateHeadcountRequest) (*localmodel.DeptHeadcount, error) {
	if s.orgDAO == nil {
		return nil, errors.New("org chart store is not configured")
	}
	hc, err := s.orgDAO.GetHeadcountByIDContext(ctx, hcID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrHeadcountNotFound
		}
		return nil, err
	}
	if err := assertSameTenant(ctx, hc.TenantID); err != nil {
		return nil, ErrHeadcountNotFound
	}
	if deptID > 0 && hc.DepartmentID != deptID {
		return nil, ErrHeadcountNotFound
	}
	if req.PostID != nil {
		if *req.PostID > 0 {
			if _, err := s.orgDAO.GetPostInTenantContext(ctx, *req.PostID); err != nil {
				if errors.Is(err, gorm.ErrRecordNotFound) {
					return nil, ErrPostNotInTenant
				}
				return nil, err
			}
		}
		hc.PostID = *req.PostID
	}
	if req.Title != nil {
		title := strings.TrimSpace(*req.Title)
		if title != "" {
			hc.Title = title
		}
	}
	if req.JobLevel != nil {
		hc.JobLevel = strings.TrimSpace(*req.JobLevel)
	}
	if req.Status != nil {
		st := strings.TrimSpace(*req.Status)
		if !localmodel.IsValidHeadcountStatus(st) {
			return nil, ErrInvalidHeadcountStatus
		}
		hc.Status = st
	}
	if req.CandidateName != nil {
		hc.CandidateName = strings.TrimSpace(*req.CandidateName)
	}
	if req.Remark != nil {
		hc.Remark = strings.TrimSpace(*req.Remark)
	}
	if req.Sort != nil {
		hc.Sort = *req.Sort
	}
	if err := s.orgDAO.UpdateHeadcountContext(ctx, hc); err != nil {
		return nil, err
	}
	return hc, nil
}

func (s *DepartmentService) DeleteHeadcountContext(ctx context.Context, deptID, hcID uint) error {
	if s.orgDAO == nil {
		return errors.New("org chart store is not configured")
	}
	hc, err := s.orgDAO.GetHeadcountByIDContext(ctx, hcID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrHeadcountNotFound
		}
		return err
	}
	if err := assertSameTenant(ctx, hc.TenantID); err != nil {
		return ErrHeadcountNotFound
	}
	if deptID > 0 && hc.DepartmentID != deptID {
		return ErrHeadcountNotFound
	}
	if err := s.orgDAO.DeleteHeadcountContext(ctx, hcID); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrHeadcountNotFound
		}
		return err
	}
	return nil
}
