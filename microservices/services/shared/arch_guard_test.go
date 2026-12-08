package shared_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

const modulePrefix = "github.com/go-admin-kit/services/"

type archViolation struct {
	rule string
	file string
	imp  string
}

func isRawErrorDotErrorCall(expr ast.Expr) bool {
	call, ok := expr.(*ast.CallExpr)
	if !ok || len(call.Args) != 0 {
		return false
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	return ok && sel.Sel.Name == "Error"
}

func inspectFileBodyGuards(fset *token.FileSet, path, relSlash string, violations *[]archViolation) error {
	needAdapterCheck := strings.HasPrefix(relSlash, "ai/internal/agentadapter/")
	needAITableCheck := strings.HasPrefix(relSlash, "ai/")
	if !needAdapterCheck && !needAITableCheck {
		return nil
	}
	parsed, err := parser.ParseFile(fset, path, nil, 0)
	if err != nil {
		return err
	}
	ast.Inspect(parsed, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return true
		}

		// 6. agentadapter 禁止把后端/存储原始 err.Error() 直接透传给模型可见的 NewRecoverableToolError
		//    （仅允许纯本地语法/表达式校验错误码 invalid_arguments / invalid_expression）。
		if needAdapterCheck && sel.Sel.Name == "NewRecoverableToolError" && len(call.Args) >= 2 {
			code := ""
			if lit, ok := call.Args[0].(*ast.BasicLit); ok && lit.Kind == token.STRING {
				if unq, err := strconv.Unquote(lit.Value); err == nil {
					code = unq
				}
			}
			allowedLocalCode := code == "invalid_arguments" || code == "invalid_expression"
			if !allowedLocalCode && isRawErrorDotErrorCall(call.Args[1]) {
				*violations = append(*violations, archViolation{
					rule: "agentadapter-raw-error-leak",
					file: relSlash,
					imp:  "NewRecoverableToolError(" + strconv.Quote(code) + ", err.Error())",
				})
			}
		}

		// 7. ai 服务调用 .Table("...") 访问业务表时必须带 ai_svc. schema 限定前缀
		if needAITableCheck && sel.Sel.Name == "Table" && len(call.Args) >= 1 {
			if lit, ok := call.Args[0].(*ast.BasicLit); ok && lit.Kind == token.STRING {
				if tbl, err := strconv.Unquote(lit.Value); err == nil {
					lower := strings.ToLower(strings.TrimSpace(tbl))
					if !strings.Contains(lower, ".") && (strings.HasPrefix(lower, "ai_") || strings.HasPrefix(lower, "agent_")) {
						*violations = append(*violations, archViolation{
							rule: "unqualified-business-table-query",
							file: relSlash,
							imp:  "Table(" + strconv.Quote(tbl) + ")",
						})
					}
				}
			}
		}
		return true
	})
	return nil
}

func checkServicesArchitecture(servicesRoot string) ([]archViolation, error) {
	fset := token.NewFileSet()
	var violations []archViolation

	sharedPkgRoot := filepath.Join(servicesRoot, "shared", "pkg")
	sharedConsumers := map[string]int{}
	if entries, err := os.ReadDir(sharedPkgRoot); err == nil {
		for _, entry := range entries {
			if entry.IsDir() {
				sharedConsumers[entry.Name()] = 0
			}
		}
	}

	err := filepath.WalkDir(servicesRoot, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			name := d.Name()
			if name == ".git" || name == "vendor" || name == "node_modules" || name == "testdata" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(d.Name(), ".go") {
			return nil
		}

		rel, err := filepath.Rel(servicesRoot, path)
		if err != nil {
			return err
		}
		relSlash := filepath.ToSlash(rel)
		parts := strings.Split(relSlash, "/")
		svc := ""
		if len(parts) > 1 {
			svc = parts[0]
		}
		isTest := strings.HasSuffix(d.Name(), "_test.go")

		parsed, err := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}

		if !isTest {
			if err := inspectFileBodyGuards(fset, path, relSlash, &violations); err != nil {
				return err
			}
		}

		for _, spec := range parsed.Imports {
			imp, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				continue
			}

			// 1. 禁止把 FreeSWITCH 或已退役 monolith 编进微服务 binary
			if strings.Contains(imp, "freeswitch-cc") || strings.Contains(imp, "/monolith/") || strings.HasSuffix(imp, "/monolith") {
				violations = append(violations, archViolation{
					rule: "forbidden-external-line-import",
					file: relSlash,
					imp:  imp,
				})
			}

			// 2. 禁止跨服务导入对方的 internal/ 包（共享能力一律走 shared/pkg 或 api）
			if strings.HasPrefix(imp, modulePrefix) {
				rest := strings.TrimPrefix(imp, modulePrefix)
				impParts := strings.Split(rest, "/")
				if len(impParts) >= 2 && impParts[1] == "internal" && svc != "" && impParts[0] != svc {
					violations = append(violations, archViolation{
						rule: "cross-service-internal-import",
						file: relSlash,
						imp:  imp,
					})
				}

				// 3. shared/pkg 不得反向依赖任何服务的 internal/
				if svc == "shared" && len(impParts) >= 2 && impParts[1] == "internal" {
					violations = append(violations, archViolation{
						rule: "shared-upward-import",
						file: relSlash,
						imp:  imp,
					})
				}

				// 统计 shared/pkg 外部非测试消费者
				if !isTest && len(impParts) >= 3 && impParts[0] == "shared" && impParts[1] == "pkg" {
					pkgName := impParts[2]
					if _, tracked := sharedConsumers[pkgName]; tracked {
						isSelf := svc == "shared" && len(parts) >= 3 && parts[1] == "pkg" && parts[2] == pkgName
						if !isSelf {
							sharedConsumers[pkgName]++
						}
					}
				}
			}

			// 4. Agent Kernel (ai/internal/agentcore) 保持模型/协议/Runtime 中立
			if !isTest && strings.HasPrefix(relSlash, "ai/internal/agentcore/") {
				lowerImp := strings.ToLower(imp)
				if strings.Contains(lowerImp, "/hermes") ||
					strings.HasPrefix(imp, modulePrefix+"ai/internal/ai") ||
					strings.Contains(lowerImp, "/mcp") ||
					strings.Contains(lowerImp, "openai") ||
					strings.Contains(lowerImp, "anthropic") ||
					strings.Contains(lowerImp, "clients/") {
					violations = append(violations, archViolation{
						rule: "agentcore-isolation",
						file: relSlash,
						imp:  imp,
					})
				}
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	// 5. shared/pkg 不保留零消费者孤立包
	var pkgNames []string
	for name := range sharedConsumers {
		pkgNames = append(pkgNames, name)
	}
	sort.Strings(pkgNames)
	for _, name := range pkgNames {
		if sharedConsumers[name] == 0 {
			violations = append(violations, archViolation{
				rule: "shared-zero-consumer",
				file: "shared/pkg/" + name,
				imp:  modulePrefix + "shared/pkg/" + name,
			})
		}
	}

	return violations, nil
}

func TestRepositoryArchitectureBoundaries(t *testing.T) {
	servicesRoot, err := filepath.Abs("..")
	if err != nil {
		t.Fatalf("resolve services root: %v", err)
	}
	violations, err := checkServicesArchitecture(servicesRoot)
	if err != nil {
		t.Fatalf("scan services architecture: %v", err)
	}
	if len(violations) > 0 {
		for _, v := range violations {
			t.Errorf("[%s] %s -> %s", v.rule, v.file, v.imp)
		}
	}
}

func TestArchitectureBoundariesNegativeControls(t *testing.T) {
	cases := []struct {
		name     string
		files    map[string]string
		wantRule string
	}{
		{
			name: "rejects cross-service internal import",
			files: map[string]string{
				"crm/internal/api/crm/h.go": `package crm
import _ "github.com/go-admin-kit/services/auth/internal/service/auth"
`,
			},
			wantRule: "cross-service-internal-import",
		},
		{
			name: "rejects agentcore importing hermes or provider adapter",
			files: map[string]string{
				"ai/internal/agentcore/bad.go": `package agentcore
import _ "github.com/go-admin-kit/services/ai/internal/service/hermes"
`,
			},
			wantRule: "agentcore-isolation",
		},
		{
			name: "rejects freeswitch or monolith import",
			files: map[string]string{
				"cc/internal/api/cc/bad.go": `package cc
import _ "github.com/go-admin-kit/freeswitch-cc/control-api/internal/store"
`,
			},
			wantRule: "forbidden-external-line-import",
		},
		{
			name: "rejects shared importing service internal",
			files: map[string]string{
				"shared/pkg/foo/foo.go": `package foo
import _ "github.com/go-admin-kit/services/system/internal/dao/system"
`,
				"auth/cmd/main.go": `package main
import _ "github.com/go-admin-kit/services/shared/pkg/foo"
`,
			},
			wantRule: "shared-upward-import",
		},
		{
			name: "rejects zero-consumer shared package",
			files: map[string]string{
				"shared/pkg/orphan/orphan.go": `package orphan
`,
			},
			wantRule: "shared-zero-consumer",
		},
		{
			name: "rejects raw backend err.Error() leaked into recoverable tool error",
			files: map[string]string{
				"ai/internal/agentadapter/bad_tool.go": `package agentadapter
func bad(err error) error {
	return agentcore.NewRecoverableToolError("kb_delete_failed", err.Error())
}
`,
			},
			wantRule: "agentadapter-raw-error-leak",
		},
		{
			name: "rejects unqualified business table name in ai Table() query",
			files: map[string]string{
				"ai/cmd/main.go": `package main
func bad(db interface{ Table(string) }) {
	db.Table("ai_kb_delete_audit")
}
`,
			},
			wantRule: "unqualified-business-table-query",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			for rel, content := range tc.files {
				full := filepath.Join(root, filepath.FromSlash(rel))
				if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
					t.Fatalf("mkdir: %v", err)
				}
				if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
					t.Fatalf("write fixture: %v", err)
				}
			}
			violations, err := checkServicesArchitecture(root)
			if err != nil {
				t.Fatalf("scan fixture: %v", err)
			}
			found := false
			for _, v := range violations {
				if v.rule == tc.wantRule {
					found = true
					break
				}
			}
			if !found {
				t.Fatalf("expected violation rule %q, got %+v", tc.wantRule, violations)
			}
		})
	}
}
