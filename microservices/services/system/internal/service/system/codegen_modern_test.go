package system

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestCodegenModernStandardsE2EAndI18nArtifacts(t *testing.T) {
	svc := NewCodegenServiceWithDB(newCodegenTestDB(t))
	files, err := svc.Generate(GenerateRequest{
		Table:  "demo_assets",
		Module: "assets",
		Title:  "Asset Registry",
		Fields: []FieldConfig{
			{Name: "name", Label: "Name", InList: true, InSearch: true, InForm: true, Required: true},
			{Name: "amount_cents", Label: "Amount", InList: true, InForm: true},
		},
	})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}

	byPath := map[string]string{}
	for _, f := range files {
		byPath[f.Path] = f.Content
	}

	page := byPath["microservices/web/src/pages/system/assets/index.tsx"]
	if !strings.Contains(page, `import { useTranslation } from 'react-i18next'`) {
		t.Fatalf("generated page missing useTranslation import")
	}
	if !strings.Contains(page, `variant="borderless"`) || strings.Contains(page, `bordered={false}`) {
		t.Fatalf("generated page must use Ant Design v6 variant=\"borderless\"")
	}

	dao := byPath["microservices/services/system/internal/dao/system/assets.go"]
	if strings.Contains(dao, "nolint:unbounded-find") {
		t.Fatalf("generated DAO should use explicit .Limit(...) instead of nolint suppression")
	}

	e2e := byPath["microservices/web/e2e/assets-flow.spec.ts"]
	if !strings.Contains(e2e, "@playwright/test") || !strings.Contains(e2e, "/system/assets") {
		t.Fatalf("missing or malformed Playwright E2E scaffold:\n%s", e2e)
	}

	i18nJSON := byPath["microservices/web/src/i18n/locales/assets.codegen.json"]
	var parsed map[string]string
	if err := json.Unmarshal([]byte(i18nJSON), &parsed); err != nil {
		t.Fatalf("generated i18n snippet is not valid JSON: %v\n%s", err, i18nJSON)
	}
	if parsed["Asset Registry"] != "Assets" || parsed["Name"] != "Name" {
		t.Fatalf("unexpected i18n snippet map: %v", parsed)
	}
}
