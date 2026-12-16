package openapi

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestOpenAPIPackageHasNoHanCharacters(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("read openapi dir: %v", err)
	}
	han := regexp.MustCompile(`\p{Han}`)
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".go") {
			continue
		}
		content, err := os.ReadFile(entry.Name())
		if err != nil {
			t.Fatalf("read %s: %v", entry.Name(), err)
		}
		if han.Find(content) != nil {
			t.Fatalf("%s contains non-English Han characters", entry.Name())
		}
	}
}

func TestNoDuplicateDomainSchemasOrContracts(t *testing.T) {
	seenSchemas := make(map[string]int)
	for idx, set := range domainSchemaSets() {
		for name := range set {
			if prev, exists := seenSchemas[name]; exists {
				t.Fatalf("duplicate schema %q defined in domain set %d and %d", name, prev, idx)
			}
			seenSchemas[name] = idx
		}
	}

	seenContracts := make(map[string]int)
	for idx, set := range domainContractSets() {
		for key := range set {
			if prev, exists := seenContracts[key]; exists {
				t.Fatalf("duplicate route contract %q defined in domain set %d and %d", key, prev, idx)
			}
			seenContracts[key] = idx
		}
	}
}

func TestAllRegisteredContractsResolveRefsWithoutDangling(t *testing.T) {
	var routes []gin.RouteInfo
	for _, set := range domainContractSets() {
		for key := range set {
			parts := strings.SplitN(key, " ", 2)
			if len(parts) != 2 {
				t.Fatalf("invalid contract key %q", key)
			}
			routes = append(routes, gin.RouteInfo{
				Method: parts[0],
				Path:   parts[1],
			})
		}
	}

	spec := BuildSpec(routes, Options{})
	raw, err := json.Marshal(spec)
	if err != nil {
		t.Fatalf("marshal spec: %v", err)
	}
	assertNoDanglingRefsInJSON(t, raw)
}

func TestDomainTypedContractsSpotCheckAndPublicAuthV2Security(t *testing.T) {
	cases := []struct {
		method     string
		path       string
		wantReqRef string
		wantResRef string
		wantPublic bool
	}{
		{"POST", "/api/v1/login", "#/components/schemas/LoginRequest", "#/components/schemas/LoginResponseEnvelope", true},
		{"POST", "/api/v1/auth/otp/login", "#/components/schemas/OTPLoginRequest", "#/components/schemas/LoginResponseEnvelope", true},
		{"GET", "/api/v1/oauth2/.well-known/openid-configuration", "", "#/components/schemas/OIDCDiscoveryDocument", true},
		{"GET", "/api/v1/oauth2/jwks", "", "#/components/schemas/JWKSResponse", true},
		{"POST", "/api/v1/oauth2/clients", "#/components/schemas/OAuth2ClientSaveRequest", "#/components/schemas/OAuth2ClientCreateResultEnvelope", false},
		{"GET", "/api/v1/users", "", "#/components/schemas/SystemUserPageEnvelope", false},
		{"POST", "/api/v1/roles", "#/components/schemas/SystemRoleSaveRequest", "#/components/schemas/SystemRoleEnvelope", false},
		{"GET", "/api/v1/menus/tree", "", "#/components/schemas/MenuListEnvelope", false},
		{"POST", "/api/v1/sms/send", "#/components/schemas/SendSmsRequest", "#/components/schemas/SendSmsResultEnvelope", false},
		{"GET", "/api/v1/logs/audit", "", "#/components/schemas/AuditLogListResultEnvelope", false},
		{"POST", "/api/v1/files/presign-upload", "#/components/schemas/PresignUploadRequest", "#/components/schemas/PresignUploadResponseEnvelope", false},
		{"POST", "/api/v1/bpm/instances", "#/components/schemas/BpmStartInstanceRequest", "#/components/schemas/BpmStartInstanceResultEnvelope", false},
		{"POST", "/api/v1/ticket/tickets", "#/components/schemas/TicketCreateRequest", "#/components/schemas/TicketEnvelope", false},
		{"POST", "/api/v1/ai/agent-kernel/agents", "#/components/schemas/AgentDefinitionCreateRequest", "#/components/schemas/AgentDefinitionEnvelope", false},
		{"POST", "/api/v1/ai/gateway/v1/chat/completions", "#/components/schemas/OpenAIChatCompletionsRequest", "#/components/schemas/OpenAIChatCompletionsResponse", false},
		{"GET", "/api/v1/im/agent/conversations", "", "#/components/schemas/ImAgentConversationListEnvelope", false},
		{"GET", "/api/v1/cc/calls", "", "#/components/schemas/CcCallPageEnvelope", false},
		{"GET", "/api/v1/notify/messages", "", "#/components/schemas/NotifyMessageListEnvelope", false},
	}

	routes := make([]gin.RouteInfo, 0, len(cases))
	for _, tc := range cases {
		routes = append(routes, gin.RouteInfo{Method: tc.method, Path: tc.path})
	}
	spec := BuildSpec(routes, Options{})

	for _, tc := range cases {
		method := toLowerASCII(tc.method)
		op, ok := spec.Paths[tc.path][method]
		if !ok {
			t.Fatalf("missing operation %s %s", tc.method, tc.path)
		}
		if tc.wantPublic {
			if len(op.Security) != 0 {
				t.Fatalf("public route %s %s security = %#v, want empty", tc.method, tc.path, op.Security)
			}
		} else if len(op.Security) == 0 {
			t.Fatalf("protected route %s %s missing BearerAuth security", tc.method, tc.path)
		}
		if tc.wantReqRef != "" {
			assertJSONRequestRef(t, op, tc.wantReqRef)
		}
		assertJSONResponseRef(t, op, tc.wantResRef)
	}
}

func TestGeneratedOpenAPISpecCoverageAndIntegrity(t *testing.T) {
	specPath := filepath.Join("..", "..", "docs", "openapi.json")
	raw, err := os.ReadFile(specPath)
	if err != nil {
		t.Fatalf("read %s: %v", specPath, err)
	}

	assertNoDanglingRefsInJSON(t, raw)

	var doc struct {
		OpenAPI string                                `json:"openapi"`
		Paths   map[string]map[string]json.RawMessage `json:"paths"`
		Components struct {
			Schemas map[string]json.RawMessage `json:"schemas"`
		} `json:"components"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("unmarshal openapi.json: %v", err)
	}
	if doc.OpenAPI != "3.1.0" {
		t.Fatalf("openapi version = %q, want 3.1.0", doc.OpenAPI)
	}

	type opView struct {
		Tags        []string `json:"tags"`
		RequestBody *struct {
			Content map[string]struct {
				Schema struct {
					Ref                  string `json:"$ref"`
					AdditionalProperties any    `json:"additionalProperties"`
				} `json:"schema"`
			} `json:"content"`
		} `json:"requestBody"`
		Responses map[string]struct {
			Content map[string]struct {
				Schema struct {
					Ref  string `json:"$ref"`
					Type string `json:"type"`
				} `json:"schema"`
			} `json:"content"`
		} `json:"responses"`
	}

	var totalOps, typedResp, untypedResp, typedReq, untypedReq int
	tagTotals := make(map[string]int)
	tagTyped := make(map[string]int)

	for path, methods := range doc.Paths {
		for method, opRaw := range methods {
			var op opView
			if err := json.Unmarshal(opRaw, &op); err != nil {
				t.Fatalf("unmarshal op %s %s: %v", method, path, err)
			}
			totalOps++
			tag := "unknown"
			if len(op.Tags) > 0 {
				tag = op.Tags[0]
			}
			tagTotals[tag]++

			resp200 := op.Responses["200"]
			isTypedResp := false
			for ct, mt := range resp200.Content {
				if mt.Schema.Ref != "" && mt.Schema.Ref != "#/components/schemas/ApiResponse" {
					isTypedResp = true
					break
				}
				if ct != "application/json" && mt.Schema.Type != "" {
					isTypedResp = true
					break
				}
			}
			if isTypedResp {
				typedResp++
				tagTyped[tag]++
			} else {
				untypedResp++
			}

			if op.RequestBody != nil {
				hasRef := false
				for _, mt := range op.RequestBody.Content {
					if mt.Schema.Ref != "" {
						hasRef = true
						break
					}
				}
				if hasRef {
					typedReq++
				} else {
					untypedReq++
				}
			}
		}
	}

	if totalOps < 700 {
		t.Fatalf("totalOps = %d, want >= 700", totalOps)
	}
	if untypedResp > 0 {
		t.Fatalf("found %d untyped 200 responses out of %d operations (typed=%d)", untypedResp, totalOps, typedResp)
	}
	if untypedReq > 0 {
		t.Fatalf("found %d untyped request bodies (typed=%d)", untypedReq, typedReq)
	}
	expectedDomains := []string{"common", "auth", "identity", "system", "audit", "file", "monitor", "ai", "notify", "bpm", "im", "ticket", "cc"}
	for _, domain := range expectedDomains {
		if tagTotals[domain] == 0 {
			t.Fatalf("domain %q has 0 operations in openapi.json", domain)
		}
		if tagTyped[domain] < tagTotals[domain] {
			t.Fatalf("domain %q typed responses = %d/%d, want 100%%", domain, tagTyped[domain], tagTotals[domain])
		}
	}
}

func assertNoDanglingRefsInJSON(t *testing.T, raw []byte) {
	t.Helper()
	var root map[string]any
	if err := json.Unmarshal(raw, &root); err != nil {
		t.Fatalf("unmarshal spec JSON: %v", err)
	}
	components, _ := root["components"].(map[string]any)
	schemas, _ := components["schemas"].(map[string]any)
	if len(schemas) == 0 {
		t.Fatal("components.schemas is empty")
	}

	const prefix = "#/components/schemas/"
	var walk func(node any, loc string)
	walk = func(node any, loc string) {
		switch v := node.(type) {
		case map[string]any:
			if ref, ok := v["$ref"].(string); ok {
				if !strings.HasPrefix(ref, prefix) {
					t.Fatalf("unexpected $ref format %q at %s", ref, loc)
				}
				name := strings.TrimPrefix(ref, prefix)
				if _, exists := schemas[name]; !exists {
					t.Fatalf("dangling $ref %q at %s", ref, loc)
				}
			}
			for key, val := range v {
				if key == "$ref" {
					continue
				}
				walk(val, loc+"."+key)
			}
		case []any:
			for _, item := range v {
				walk(item, loc+"[]")
			}
		}
	}
	walk(root["paths"], "paths")
	walk(schemas, "components.schemas")
}
