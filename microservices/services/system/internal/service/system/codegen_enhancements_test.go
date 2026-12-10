package system

import (
	"go/parser"
	"go/token"
	"strings"
	"testing"
)

func TestCodegenEnhancementsRBACM2ODataScopeAndUnitTest(t *testing.T) {
	db := newCodegenSchemaDB(t)
	if err := db.Exec(`CREATE TABLE IF NOT EXISTS work_orders (
		id INTEGER PRIMARY KEY,
		tenant_id INTEGER NOT NULL DEFAULT 1,
		user_id INTEGER NOT NULL DEFAULT 0,
		owner_id INTEGER,
		title TEXT NOT NULL,
		created_at DATETIME,
		updated_at DATETIME
	)`).Error; err != nil {
		t.Fatalf("ddl: %v", err)
	}

	files, err := NewCodegenServiceWithDB(db).Generate(GenerateRequest{
		Table:           "work_orders",
		Module:          "workorders",
		Title:           "工单扩展",
		TargetService:   "billing",
		EnableDataScope: true,
		Fields: []FieldConfig{
			{Name: "title", Label: "标题", InList: true, InSearch: true, InForm: true, Required: true},
			{Name: "owner_id", Label: "负责人", InList: true, InForm: true},
		},
		M2Os: []M2OConfig{
			{Field: "owner_id", TargetTable: "users", DisplayField: "username", Label: "负责人"},
		},
	})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}

	byPath := filesByPath(t, files)

	// 1. Target service routing + Traefik snippet + unit test generated.
	for _, wantPath := range []string{
		"microservices/services/billing/internal/model/workorders.go",
		"microservices/services/billing/internal/dao/billing/workorders.go",
		"microservices/services/billing/internal/service/billing/workorders.go",
		"microservices/services/billing/internal/service/billing/workorders_test.go",
		"microservices/services/billing/internal/api/billing/workorders.go",
		"microservices/services/billing/workorders.traefik.yml",
		"microservices/web/src/pages/system/workorders/index.tsx",
	} {
		if _, ok := byPath[wantPath]; !ok {
			t.Fatalf("missing expected artifact %q (got %v)", wantPath, sortedFilePaths(files))
		}
	}

	// 2. All generated Go files parse cleanly.
	for p, content := range byPath {
		if strings.HasSuffix(p, ".go") {
			if _, err := parser.ParseFile(token.NewFileSet(), p, content, parser.AllErrors); err != nil {
				t.Fatalf("parse %s failed: %v\n%s", p, err, content)
			}
		}
	}

	// 3. DataScope hook registered in DAO and API.
	dao := byPath["microservices/services/billing/internal/dao/billing/workorders.go"]
	if !strings.Contains(dao, "authz.RegisterScopedModel") || !strings.Contains(dao, `case "owner_id":`) {
		t.Fatalf("DAO missing DataScope registration or M2O RelationOptions:\n%s", dao)
	}
	apiCode := byPath["microservices/services/billing/internal/api/billing/workorders.go"]
	if !strings.Contains(apiCode, "authz.EnableDataScope") {
		t.Fatalf("API missing DataScope context hook:\n%s", apiCode)
	}

	// 4. React page includes RBAC button guards + M2O foreign-key Select.
	page := byPath["microservices/web/src/pages/system/workorders/index.tsx"]
	for _, want := range []string{
		"usePermission",
		"hasPerm('system:workorders:create')",
		"hasPerm('system:workorders:update')",
		"hasPerm('system:workorders:delete')",
		"getWorkordersRelationOptions('owner_id')",
		"owner_idOptions",
	} {
		if !strings.Contains(page, want) {
			t.Fatalf("React page missing %q:\n%s", want, page)
		}
	}

	// 5. Generated unit test exercises CRUD lifecycle.
	svcTest := byPath["microservices/services/billing/internal/service/billing/workorders_test.go"]
	if !strings.Contains(svcTest, "func TestWorkordersServiceCRUD") {
		t.Fatalf("generated unit test missing CRUD test function:\n%s", svcTest)
	}
}
