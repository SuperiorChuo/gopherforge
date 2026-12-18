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
		{"POST", "/api/v1/cc/calls/{uuid}/recording/pause", "", "#/components/schemas/CcRecordingPrivacyResultEnvelope", false},
		{"POST", "/api/v1/cc/calls/{uuid}/recording/resume", "", "#/components/schemas/CcRecordingPrivacyResultEnvelope", false},
		{"POST", "/api/v1/cc/calls/{uuid}/voice-stream/start", "#/components/schemas/CcVoiceStreamStartRequest", "#/components/schemas/CcVoiceStreamStateResultEnvelope", false},
		{"POST", "/api/v1/cc/calls/{uuid}/voice-stream/stop", "", "#/components/schemas/CcVoiceStreamStateResultEnvelope", false},
		{"GET", "/api/v1/cc/calls/{uuid}/live-transcript", "", "#/components/schemas/CcCallLiveTranscriptEnvelope", false},
		{"GET", "/api/v1/cc/internal/voice-stream", "", "#/components/schemas/WebSocketUpgradeResponse", false},
		{"GET", "/api/v1/cc/live-alerts", "", "#/components/schemas/CcLiveAlertPageEnvelope", false},
		{"POST", "/api/v1/cc/live-alerts/{id}/ack", "", "#/components/schemas/CcLiveAlertAckResultEnvelope", false},
		{"GET", "/api/v1/cc/reports/quality", "", "#/components/schemas/CcReportQualityEnvelope", false},
		{"GET", "/api/v1/cc/webphone/config", "", "#/components/schemas/CcWebPhoneConfigEnvelope", false},
		{"GET", "/api/v1/cc/acd/queues", "", "#/components/schemas/CcACDQueueListEnvelope", false},
		{"POST", "/api/v1/cc/acd/queues", "#/components/schemas/CcACDQueueCreateRequest", "#/components/schemas/CcACDQueueEnvelope", false},
		{"GET", "/api/v1/cc/acd/queues/{id}/stats", "", "#/components/schemas/CcACDQueueStatsEnvelope", false},
		{"PUT", "/api/v1/cc/acd/agents/{user_id}/skills", "#/components/schemas/CcACDAgentSkillsSetRequest", "#/components/schemas/CcACDAgentSkillsResultEnvelope", false},
		{"PUT", "/api/v1/cc/acd/agents/me/state", "#/components/schemas/CcACDAgentStateUpdateRequest", "#/components/schemas/CcACDAgentCapacityEnvelope", false},
		{"POST", "/api/v1/cc/acd/omnichannel/slot", "#/components/schemas/CcACDOmnichannelSlotRequest", "#/components/schemas/CcACDAgentCapacityEnvelope", false},
		{"GET", "/api/v1/cc/acd/wallboard", "", "#/components/schemas/CcACDWallboardEnvelope", false},
		{"POST", "/api/v1/cc/acd/enqueue", "#/components/schemas/CcACDEnqueueRequest", "#/components/schemas/CcACDEnqueueResultEnvelope", false},
		{"GET", "/api/v1/cc/caller-ids", "", "#/components/schemas/CcCallerIDListEnvelope", false},
		{"POST", "/api/v1/cc/campaigns/{id}/dialer/start", "", "#/components/schemas/CcDialerControlResultEnvelope", false},
		{"GET", "/api/v1/cc/campaigns/{id}/dialer/stats", "", "#/components/schemas/CcDialerPacingStatsEnvelope", false},
		{"GET", "/api/v1/cc/cluster/nodes", "", "#/components/schemas/CcFsNodeListResponseEnvelope", false},
		{"POST", "/api/v1/cc/cluster/nodes", "#/components/schemas/CcFsNodeSaveRequest", "#/components/schemas/CcFsNodeResponseEnvelope", false},
		{"PUT", "/api/v1/cc/cluster/nodes/{id}", "#/components/schemas/CcFsNodeSaveRequest", "#/components/schemas/CcFsNodeResponseEnvelope", false},
		{"DELETE", "/api/v1/cc/cluster/nodes/{id}", "", "#/components/schemas/DeletedResultEnvelope", false},
		{"POST", "/api/v1/cc/cluster/nodes/{id}/drain", "#/components/schemas/CcFsNodeDrainRequest", "#/components/schemas/CcFsNodeResponseEnvelope", false},
		{"GET", "/api/v1/cc/cluster/topology", "", "#/components/schemas/CcClusterTopologyResponseEnvelope", false},
		{"GET", "/api/v1/cc/cluster/sip-domains", "", "#/components/schemas/CcSipDomainListResponseEnvelope", false},
		{"GET", "/api/v1/cc/sip-domain", "", "#/components/schemas/CcTenantSipDomainResponseEnvelope", false},
		{"PUT", "/api/v1/cc/sip-domain", "#/components/schemas/CcSipDomainSaveRequest", "#/components/schemas/CcSipDomainResponseEnvelope", false},
		{"GET", "/api/v1/cc/voicebots", "", "#/components/schemas/CcVoicebotListResponseEnvelope", false},
		{"POST", "/api/v1/cc/voicebots", "#/components/schemas/CcVoicebotSaveRequest", "#/components/schemas/CcVoicebotResponseEnvelope", false},
		{"POST", "/api/v1/cc/calls/{uuid}/voicebot/start", "#/components/schemas/CcVoicebotStartRequest", "#/components/schemas/CcVoicebotSessionResponseEnvelope", false},
		{"POST", "/api/v1/cc/calls/{uuid}/voicebot/handoff", "#/components/schemas/CcVoicebotHandoffRequest", "#/components/schemas/CcVoicebotHandoffResponseEnvelope", false},
		{"POST", "/api/v1/cc/calls/{uuid}/voicebot/turn", "#/components/schemas/CcVoicebotTurnRequest", "#/components/schemas/CcVoicebotTurnResponseEnvelope", false},
		{"GET", "/api/v1/cc/calls/{uuid}/voicebot/session", "", "#/components/schemas/CcVoicebotCallSessionResponseEnvelope", false},
		{"GET", "/api/v1/cc/voicebot/sessions", "", "#/components/schemas/CcVoicebotSessionListResponseEnvelope", false},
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
		OpenAPI    string                                `json:"openapi"`
		Paths      map[string]map[string]json.RawMessage `json:"paths"`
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

func TestCcPhase0QualityComplianceAndWebPhoneSchemas(t *testing.T) {
	spec := BuildSpec([]gin.RouteInfo{
		{Method: "POST", Path: "/api/v1/cc/calls/:uuid/recording/pause"},
		{Method: "POST", Path: "/api/v1/cc/calls/:uuid/recording/resume"},
		{Method: "GET", Path: "/api/v1/cc/reports/quality"},
		{Method: "GET", Path: "/api/v1/cc/webphone/config"},
	}, Options{})

	for _, path := range []string{
		"/api/v1/cc/calls/{uuid}/recording/pause",
		"/api/v1/cc/calls/{uuid}/recording/resume",
	} {
		op, ok := spec.Paths[path]["post"]
		if !ok {
			t.Fatalf("missing POST %s", path)
		}
		if op.RequestBody != nil {
			t.Fatalf("POST %s should not declare a requestBody", path)
		}
		assertJSONResponseRef(t, op, "#/components/schemas/CcRecordingPrivacyResultEnvelope")
	}

	qualityOp, ok := spec.Paths["/api/v1/cc/reports/quality"]["get"]
	if !ok {
		t.Fatal("missing GET /api/v1/cc/reports/quality")
	}
	assertJSONResponseRef(t, qualityOp, "#/components/schemas/CcReportQualityEnvelope")

	ccCall := spec.Components.Schemas["CcCall"]
	requiredFields := make(map[string]bool, len(ccCall.Required))
	for _, name := range ccCall.Required {
		requiredFields[name] = true
	}
	optionalQualityFields := map[string]string{
		"mos":                   "number",
		"jitter_ms":             "number",
		"packet_loss_pct":       "number",
		"pdd_ms":                "integer",
		"hangup_disposition":    "string",
		"gateway_name":          "string",
		"recording_storage_key": "string",
		"recording_sha256":      "string",
		"recording_size_bytes":  "integer",
		"recording_paused":      "boolean",
		"recording_expires_at":  "string",
	}
	for field, wantType := range optionalQualityFields {
		prop, exists := ccCall.Properties[field]
		if !exists {
			t.Fatalf("CcCall missing optional property %q", field)
		}
		if prop.Type != wantType {
			t.Fatalf("CcCall.%s type = %q, want %q", field, prop.Type, wantType)
		}
		if requiredFields[field] {
			t.Fatalf("CcCall.%s must be optional, but is listed in required", field)
		}
	}

	wpCfg := spec.Components.Schemas["CcWebPhoneConfig"]
	iceProp, exists := wpCfg.Properties["ice_servers"]
	if !exists || iceProp.Items == nil || iceProp.Items.Ref != "#/components/schemas/CcICEServer" {
		t.Fatalf("CcWebPhoneConfig.ice_servers = %#v, want array of CcICEServer", iceProp)
	}
	iceServer := spec.Components.Schemas["CcICEServer"]
	for _, field := range []string{"urls", "username", "credential"} {
		if _, exists := iceServer.Properties[field]; !exists {
			t.Fatalf("CcICEServer missing property %q", field)
		}
	}
}

func TestCcPhase1RealtimeVoiceAISchemas(t *testing.T) {
	spec := BuildSpec([]gin.RouteInfo{
		{Method: "GET", Path: "/api/v1/cc/internal/voice-stream"},
		{Method: "POST", Path: "/api/v1/cc/calls/:uuid/voice-stream/start"},
		{Method: "POST", Path: "/api/v1/cc/calls/:uuid/voice-stream/stop"},
		{Method: "GET", Path: "/api/v1/cc/calls/:uuid/live-transcript"},
		{Method: "GET", Path: "/api/v1/cc/live-alerts"},
		{Method: "POST", Path: "/api/v1/cc/live-alerts/:id/ack"},
	}, Options{})

	wsOp, ok := spec.Paths["/api/v1/cc/internal/voice-stream"]["get"]
	if !ok {
		t.Fatal("missing GET /api/v1/cc/internal/voice-stream")
	}
	if !wsOp.XWebSocket {
		t.Fatal("GET /api/v1/cc/internal/voice-stream should set x-websocket=true")
	}
	assertJSONResponseRef(t, wsOp, "#/components/schemas/WebSocketUpgradeResponse")
	assertJSONResponseRefAtStatus(t, wsOp, "503", "#/components/schemas/ApiResponse")
	for _, qp := range []string{"call_id", "tenant_id", "mode", "mix_type", "rate", "ts", "sig"} {
		_ = queryParameter(t, wsOp, qp)
	}

	startOp, ok := spec.Paths["/api/v1/cc/calls/{uuid}/voice-stream/start"]["post"]
	if !ok {
		t.Fatal("missing POST /api/v1/cc/calls/{uuid}/voice-stream/start")
	}
	if startOp.RequestBody == nil || startOp.RequestBody.Required {
		t.Fatal("POST voice-stream/start should have an optional requestBody")
	}
	assertJSONRequestRef(t, startOp, "#/components/schemas/CcVoiceStreamStartRequest")
	assertJSONResponseRef(t, startOp, "#/components/schemas/CcVoiceStreamStateResultEnvelope")

	stopOp, ok := spec.Paths["/api/v1/cc/calls/{uuid}/voice-stream/stop"]["post"]
	if !ok {
		t.Fatal("missing POST /api/v1/cc/calls/{uuid}/voice-stream/stop")
	}
	if stopOp.RequestBody != nil {
		t.Fatal("POST voice-stream/stop should not declare a requestBody")
	}
	assertJSONResponseRef(t, stopOp, "#/components/schemas/CcVoiceStreamStateResultEnvelope")

	transcriptOp, ok := spec.Paths["/api/v1/cc/calls/{uuid}/live-transcript"]["get"]
	if !ok {
		t.Fatal("missing GET /api/v1/cc/calls/{uuid}/live-transcript")
	}
	assertJSONResponseRef(t, transcriptOp, "#/components/schemas/CcCallLiveTranscriptEnvelope")
	assertJSONResponseRefAtStatus(t, transcriptOp, "404", "#/components/schemas/ApiResponse")

	alertsOp, ok := spec.Paths["/api/v1/cc/live-alerts"]["get"]
	if !ok {
		t.Fatal("missing GET /api/v1/cc/live-alerts")
	}
	assertJSONResponseRef(t, alertsOp, "#/components/schemas/CcLiveAlertPageEnvelope")
	if got := queryParameter(t, alertsOp, "acknowledged").Schema.Type; got != "boolean" {
		t.Fatalf("live-alerts acknowledged query type = %q, want boolean", got)
	}
	for _, qp := range []string{"call_id", "page", "page_size"} {
		_ = queryParameter(t, alertsOp, qp)
	}

	ackOp, ok := spec.Paths["/api/v1/cc/live-alerts/{id}/ack"]["post"]
	if !ok {
		t.Fatal("missing POST /api/v1/cc/live-alerts/{id}/ack")
	}
	if ackOp.RequestBody != nil {
		t.Fatal("POST live-alerts/{id}/ack should not declare a requestBody")
	}
	assertJSONResponseRef(t, ackOp, "#/components/schemas/CcLiveAlertAckResultEnvelope")
	assertJSONResponseRefAtStatus(t, ackOp, "404", "#/components/schemas/ApiResponse")

	ccCall := spec.Components.Schemas["CcCall"]
	requiredFields := make(map[string]bool, len(ccCall.Required))
	for _, name := range ccCall.Required {
		requiredFields[name] = true
	}
	optionalRealtimeFields := map[string]string{
		"amd_result":       "string",
		"amd_latency_ms":   "integer",
		"ai_assist_count":  "integer",
		"live_alert_count": "integer",
	}
	for field, wantType := range optionalRealtimeFields {
		prop, exists := ccCall.Properties[field]
		if !exists {
			t.Fatalf("CcCall missing optional property %q", field)
		}
		if prop.Type != wantType {
			t.Fatalf("CcCall.%s type = %q, want %q", field, prop.Type, wantType)
		}
		if requiredFields[field] {
			t.Fatalf("CcCall.%s must be optional, but is listed in required", field)
		}
	}
}

func TestCcPhase2ACDDialerAndCallerIDSchemas(t *testing.T) {
	spec := BuildSpec([]gin.RouteInfo{
		{Method: "GET", Path: "/api/v1/cc/acd/queues"},
		{Method: "POST", Path: "/api/v1/cc/acd/queues"},
		{Method: "PUT", Path: "/api/v1/cc/acd/queues/:id"},
		{Method: "DELETE", Path: "/api/v1/cc/acd/queues/:id"},
		{Method: "GET", Path: "/api/v1/cc/acd/queues/:id/stats"},
		{Method: "GET", Path: "/api/v1/cc/acd/skills"},
		{Method: "POST", Path: "/api/v1/cc/acd/skills"},
		{Method: "DELETE", Path: "/api/v1/cc/acd/skills/:id"},
		{Method: "GET", Path: "/api/v1/cc/acd/agents/skills"},
		{Method: "PUT", Path: "/api/v1/cc/acd/agents/:user_id/skills"},
		{Method: "GET", Path: "/api/v1/cc/acd/agents/capacity"},
		{Method: "PUT", Path: "/api/v1/cc/acd/agents/me/state"},
		{Method: "POST", Path: "/api/v1/cc/acd/omnichannel/slot"},
		{Method: "GET", Path: "/api/v1/cc/acd/wallboard"},
		{Method: "POST", Path: "/api/v1/cc/acd/enqueue"},
		{Method: "GET", Path: "/api/v1/cc/caller-ids"},
		{Method: "POST", Path: "/api/v1/cc/caller-ids"},
		{Method: "PUT", Path: "/api/v1/cc/caller-ids/:id"},
		{Method: "DELETE", Path: "/api/v1/cc/caller-ids/:id"},
		{Method: "POST", Path: "/api/v1/cc/campaigns/:id/dialer/start"},
		{Method: "POST", Path: "/api/v1/cc/campaigns/:id/dialer/pause"},
		{Method: "GET", Path: "/api/v1/cc/campaigns/:id/dialer/stats"},
	}, Options{})

	checks := []struct {
		method     string
		path       string
		wantReqRef string
		wantNoBody bool
		wantResRef string
		want404    bool
	}{
		{"get", "/api/v1/cc/acd/queues", "", false, "#/components/schemas/CcACDQueueListEnvelope", false},
		{"post", "/api/v1/cc/acd/queues", "#/components/schemas/CcACDQueueCreateRequest", false, "#/components/schemas/CcACDQueueEnvelope", false},
		{"put", "/api/v1/cc/acd/queues/{id}", "#/components/schemas/CcACDQueueUpdateRequest", false, "#/components/schemas/CcACDQueueEnvelope", true},
		{"delete", "/api/v1/cc/acd/queues/{id}", "", false, "#/components/schemas/DeletedResultEnvelope", true},
		{"get", "/api/v1/cc/acd/queues/{id}/stats", "", false, "#/components/schemas/CcACDQueueStatsEnvelope", true},
		{"get", "/api/v1/cc/acd/skills", "", false, "#/components/schemas/CcACDSkillListEnvelope", false},
		{"post", "/api/v1/cc/acd/skills", "#/components/schemas/CcACDSkillCreateRequest", false, "#/components/schemas/CcACDSkillEnvelope", false},
		{"delete", "/api/v1/cc/acd/skills/{id}", "", false, "#/components/schemas/DeletedResultEnvelope", true},
		{"get", "/api/v1/cc/acd/agents/skills", "", false, "#/components/schemas/CcACDAgentSkillListEnvelope", false},
		{"put", "/api/v1/cc/acd/agents/{user_id}/skills", "#/components/schemas/CcACDAgentSkillsSetRequest", false, "#/components/schemas/CcACDAgentSkillsResultEnvelope", true},
		{"get", "/api/v1/cc/acd/agents/capacity", "", false, "#/components/schemas/CcACDAgentCapacityListEnvelope", false},
		{"put", "/api/v1/cc/acd/agents/me/state", "#/components/schemas/CcACDAgentStateUpdateRequest", false, "#/components/schemas/CcACDAgentCapacityEnvelope", false},
		{"post", "/api/v1/cc/acd/omnichannel/slot", "#/components/schemas/CcACDOmnichannelSlotRequest", false, "#/components/schemas/CcACDAgentCapacityEnvelope", false},
		{"get", "/api/v1/cc/acd/wallboard", "", false, "#/components/schemas/CcACDWallboardEnvelope", false},
		{"post", "/api/v1/cc/acd/enqueue", "#/components/schemas/CcACDEnqueueRequest", false, "#/components/schemas/CcACDEnqueueResultEnvelope", true},
		{"get", "/api/v1/cc/caller-ids", "", false, "#/components/schemas/CcCallerIDListEnvelope", false},
		{"post", "/api/v1/cc/caller-ids", "#/components/schemas/CcCallerIDCreateRequest", false, "#/components/schemas/CcCallerIDEnvelope", false},
		{"put", "/api/v1/cc/caller-ids/{id}", "#/components/schemas/CcCallerIDUpdateRequest", false, "#/components/schemas/CcCallerIDEnvelope", true},
		{"delete", "/api/v1/cc/caller-ids/{id}", "", false, "#/components/schemas/DeletedResultEnvelope", true},
		{"post", "/api/v1/cc/campaigns/{id}/dialer/start", "", true, "#/components/schemas/CcDialerControlResultEnvelope", true},
		{"post", "/api/v1/cc/campaigns/{id}/dialer/pause", "", true, "#/components/schemas/CcDialerControlResultEnvelope", true},
		{"get", "/api/v1/cc/campaigns/{id}/dialer/stats", "", false, "#/components/schemas/CcDialerPacingStatsEnvelope", true},
	}

	for _, tc := range checks {
		op, ok := spec.Paths[tc.path][tc.method]
		if !ok {
			t.Fatalf("missing operation %s %s", tc.method, tc.path)
		}
		if len(op.Security) == 0 {
			t.Fatalf("protected Phase 2 route %s %s missing BearerAuth security", tc.method, tc.path)
		}
		if tc.wantNoBody && op.RequestBody != nil {
			t.Fatalf("%s %s should not declare a requestBody", tc.method, tc.path)
		}
		if tc.wantReqRef != "" {
			assertJSONRequestRef(t, op, tc.wantReqRef)
		}
		assertJSONResponseRef(t, op, tc.wantResRef)
		if tc.want404 {
			assertJSONResponseRefAtStatus(t, op, "404", "#/components/schemas/ApiResponse")
		}
	}

	agentSkillsOp := spec.Paths["/api/v1/cc/acd/agents/skills"]["get"]
	for _, qp := range []string{"user_id", "queue_id"} {
		if got := queryParameter(t, agentSkillsOp, qp).Schema.Type; got != "integer" {
			t.Fatalf("acd/agents/skills %s query type = %q, want integer", qp, got)
		}
	}

	slotReq := spec.Components.Schemas["CcACDOmnichannelSlotRequest"]
	assertSchemaIntegerEnum(t, slotReq.Properties["delta"], -1, 1)

	dialerFields := map[string]string{
		"dial_mode":             "string",
		"acd_queue_id":          "integer",
		"max_concurrency":       "integer",
		"pacing_ratio":          "number",
		"target_abandon_rate":   "number",
		"enable_amd":            "boolean",
		"call_window_start":     "string",
		"call_window_end":       "string",
		"max_attempts_per_lead": "integer",
		"retry_interval_min":    "integer",
		"dialer_running":        "boolean",
	}
	ccCampaign := spec.Components.Schemas["CcCampaign"]
	campaignReqFields := make(map[string]bool, len(ccCampaign.Required))
	for _, name := range ccCampaign.Required {
		campaignReqFields[name] = true
	}
	ccCampaignSave := spec.Components.Schemas["CcCampaignSaveRequest"]
	for field, wantType := range dialerFields {
		prop, exists := ccCampaign.Properties[field]
		if !exists {
			t.Fatalf("CcCampaign missing dialer property %q", field)
		}
		if prop.Type != wantType {
			t.Fatalf("CcCampaign.%s type = %q, want %q", field, prop.Type, wantType)
		}
		if campaignReqFields[field] {
			t.Fatalf("CcCampaign.%s must remain optional for backwards compatibility", field)
		}
		saveProp, saveExists := ccCampaignSave.Properties[field]
		if !saveExists {
			t.Fatalf("CcCampaignSaveRequest missing dialer property %q", field)
		}
		if saveProp.Type != wantType {
			t.Fatalf("CcCampaignSaveRequest.%s type = %q, want %q", field, saveProp.Type, wantType)
		}
	}

	acdQueue := spec.Components.Schemas["CcACDQueue"]
	for _, field := range []string{"strategy", "moh_prompt", "ring_timeout_sec", "overflow_action", "sticky_agent_days"} {
		if _, exists := acdQueue.Properties[field]; !exists {
			t.Fatalf("CcACDQueue missing property %q", field)
		}
	}
	acdQueueStats := spec.Components.Schemas["CcACDQueueStats"]
	for _, field := range []string{"queue_id", "queue_name", "queue_code", "service_level_pct", "abandon_rate_pct", "avg_speed_of_answer_ms"} {
		if _, exists := acdQueueStats.Properties[field]; !exists {
			t.Fatalf("CcACDQueueStats missing property %q", field)
		}
	}
	callerID := spec.Components.Schemas["CcCallerID"]
	for _, field := range []string{"number", "gateway_name", "daily_limit", "used_today", "used_date", "cooldown_sec", "weight", "last_used_at"} {
		if _, exists := callerID.Properties[field]; !exists {
			t.Fatalf("CcCallerID missing property %q", field)
		}
	}
	assertNotRequired(t, callerID.Required, "last_used_at")
	agentCap := spec.Components.Schemas["CcACDAgentCapacity"]
	assertNotRequired(t, agentCap.Required, "last_call_ended_at", "wrap_up_until")
	wallboard := spec.Components.Schemas["CcACDWallboard"]
	if wallboard.Properties["queues"].Items == nil || wallboard.Properties["queues"].Items.Ref != "#/components/schemas/CcACDQueueStats" {
		t.Fatalf("CcACDWallboard.queues item ref = %#v, want CcACDQueueStats", wallboard.Properties["queues"].Items)
	}
	if wallboard.Properties["agents"].Items == nil || wallboard.Properties["agents"].Items.Ref != "#/components/schemas/CcACDAgentCapacity" {
		t.Fatalf("CcACDWallboard.agents item ref = %#v, want CcACDAgentCapacity", wallboard.Properties["agents"].Items)
	}
	if wallboard.Properties["active_campaigns"].Items == nil || wallboard.Properties["active_campaigns"].Items.Ref != "#/components/schemas/CcDialerPacingStats" {
		t.Fatalf("CcACDWallboard.active_campaigns item ref = %#v, want CcDialerPacingStats", wallboard.Properties["active_campaigns"].Items)
	}
	if wallboard.Properties["summary"].Ref != "#/components/schemas/CcACDWallboardSummary" {
		t.Fatalf("CcACDWallboard.summary ref = %q, want CcACDWallboardSummary", wallboard.Properties["summary"].Ref)
	}
}

func TestCcPhase3ClusterSipDomainSchemas(t *testing.T) {
	spec := BuildSpec([]gin.RouteInfo{
		{Method: "GET", Path: "/api/v1/cc/cluster/nodes"},
		{Method: "POST", Path: "/api/v1/cc/cluster/nodes"},
		{Method: "PUT", Path: "/api/v1/cc/cluster/nodes/:id"},
		{Method: "DELETE", Path: "/api/v1/cc/cluster/nodes/:id"},
		{Method: "POST", Path: "/api/v1/cc/cluster/nodes/:id/drain"},
		{Method: "GET", Path: "/api/v1/cc/cluster/topology"},
		{Method: "GET", Path: "/api/v1/cc/cluster/sip-domains"},
		{Method: "GET", Path: "/api/v1/cc/sip-domain"},
		{Method: "PUT", Path: "/api/v1/cc/sip-domain"},
	}, Options{})

	checks := []struct {
		method      string
		path        string
		wantReqRef  string
		wantOptBody bool
		wantResRef  string
		want404     bool
		wantIDParam bool
	}{
		{"get", "/api/v1/cc/cluster/nodes", "", false, "#/components/schemas/CcFsNodeListResponseEnvelope", false, false},
		{"post", "/api/v1/cc/cluster/nodes", "#/components/schemas/CcFsNodeSaveRequest", false, "#/components/schemas/CcFsNodeResponseEnvelope", false, false},
		{"put", "/api/v1/cc/cluster/nodes/{id}", "#/components/schemas/CcFsNodeSaveRequest", false, "#/components/schemas/CcFsNodeResponseEnvelope", true, true},
		{"delete", "/api/v1/cc/cluster/nodes/{id}", "", false, "#/components/schemas/DeletedResultEnvelope", true, true},
		{"post", "/api/v1/cc/cluster/nodes/{id}/drain", "#/components/schemas/CcFsNodeDrainRequest", true, "#/components/schemas/CcFsNodeResponseEnvelope", true, true},
		{"get", "/api/v1/cc/cluster/topology", "", false, "#/components/schemas/CcClusterTopologyResponseEnvelope", false, false},
		{"get", "/api/v1/cc/cluster/sip-domains", "", false, "#/components/schemas/CcSipDomainListResponseEnvelope", false, false},
		{"get", "/api/v1/cc/sip-domain", "", false, "#/components/schemas/CcTenantSipDomainResponseEnvelope", false, false},
		{"put", "/api/v1/cc/sip-domain", "#/components/schemas/CcSipDomainSaveRequest", false, "#/components/schemas/CcSipDomainResponseEnvelope", false, false},
	}

	for _, tc := range checks {
		op, ok := spec.Paths[tc.path][tc.method]
		if !ok {
			t.Fatalf("missing operation %s %s", tc.method, tc.path)
		}
		if len(op.Security) == 0 {
			t.Fatalf("protected Phase 3 route %s %s missing BearerAuth security", tc.method, tc.path)
		}
		if tc.wantReqRef != "" {
			assertJSONRequestRef(t, op, tc.wantReqRef)
			if tc.wantOptBody && op.RequestBody.Required {
				t.Fatalf("%s %s requestBody should be optional", tc.method, tc.path)
			}
			if !tc.wantOptBody && !op.RequestBody.Required {
				t.Fatalf("%s %s requestBody should be required", tc.method, tc.path)
			}
		} else if op.RequestBody != nil {
			t.Fatalf("%s %s should not declare a requestBody", tc.method, tc.path)
		}
		assertJSONResponseRef(t, op, tc.wantResRef)
		if tc.want404 {
			assertJSONResponseRefAtStatus(t, op, "404", "#/components/schemas/ApiResponse")
		}
		if tc.wantIDParam {
			foundID := false
			for _, p := range op.Parameters {
				if p.In == "path" && p.Name == "id" && p.Required && p.Schema.Type == "integer" {
					foundID = true
					break
				}
			}
			if !foundID {
				t.Fatalf("%s %s missing required integer path parameter id: %#v", tc.method, tc.path, op.Parameters)
			}
		}
	}

	fsNode := spec.Components.Schemas["CcFsNode"]
	assertRequired(t, fsNode.Required,
		"id", "name", "esl_host", "esl_port", "sip_uri", "weight", "status",
		"active_calls", "max_calls", "region", "created_at", "updated_at",
	)
	assertNotRequired(t, fsNode.Required, "last_heartbeat_at")
	assertSchemaStringEnum(t, fsNode.Properties["status"], "active", "draining", "offline")
	hbProp := fsNode.Properties["last_heartbeat_at"]
	if len(hbProp.AnyOf) != 2 || hbProp.AnyOf[0].Type != "string" || hbProp.AnyOf[0].Format != "date-time" || hbProp.AnyOf[1].Type != "null" {
		t.Fatalf("CcFsNode.last_heartbeat_at = %#v, want nullable date-time", hbProp)
	}

	saveNodeReq := spec.Components.Schemas["CcFsNodeSaveRequest"]
	if len(saveNodeReq.Required) != 0 {
		t.Fatalf("CcFsNodeSaveRequest.Required = %#v, want empty to support partial updates", saveNodeReq.Required)
	}
	assertSchemaStringEnum(t, saveNodeReq.Properties["status"], "active", "draining", "offline")

	nodeListResp := spec.Components.Schemas["CcFsNodeListResponse"]
	assertRequired(t, nodeListResp.Required, "items")
	if nodeListResp.Properties["items"].Items == nil || nodeListResp.Properties["items"].Items.Ref != "#/components/schemas/CcFsNode" {
		t.Fatalf("CcFsNodeListResponse.items item ref = %#v, want CcFsNode", nodeListResp.Properties["items"].Items)
	}

	nodeResp := spec.Components.Schemas["CcFsNodeResponse"]
	assertRequired(t, nodeResp.Required, "node")
	if nodeResp.Properties["node"].Ref != "#/components/schemas/CcFsNode" {
		t.Fatalf("CcFsNodeResponse.node ref = %q, want CcFsNode", nodeResp.Properties["node"].Ref)
	}

	drainReq := spec.Components.Schemas["CcFsNodeDrainRequest"]
	assertNotRequired(t, drainReq.Required, "drain")
	assertPropertyType(t, drainReq, "drain", "boolean")

	topology := spec.Components.Schemas["CcClusterTopology"]
	assertRequired(t, topology.Required,
		"sbc_enabled", "sbc_host", "sbc_wss_url", "rtpengine_enabled", "rtpengine_host",
		"total_nodes", "active_nodes", "draining_nodes", "offline_nodes",
		"total_active_calls", "total_max_calls", "utilization_pct", "dispatcher_preview", "nodes",
	)
	assertPropertyType(t, topology, "utilization_pct", "number")
	if topology.Properties["nodes"].Items == nil || topology.Properties["nodes"].Items.Ref != "#/components/schemas/CcFsNode" {
		t.Fatalf("CcClusterTopology.nodes item ref = %#v, want CcFsNode", topology.Properties["nodes"].Items)
	}

	topologyResp := spec.Components.Schemas["CcClusterTopologyResponse"]
	assertRequired(t, topologyResp.Required, "topology")
	if topologyResp.Properties["topology"].Ref != "#/components/schemas/CcClusterTopology" {
		t.Fatalf("CcClusterTopologyResponse.topology ref = %q, want CcClusterTopology", topologyResp.Properties["topology"].Ref)
	}

	sipDomain := spec.Components.Schemas["CcSipDomain"]
	assertRequired(t, sipDomain.Required,
		"id", "tenant_id", "domain", "display_name", "max_concurrent_calls",
		"max_registrations", "sbc_wss_url", "rtp_profile", "enabled", "created_at", "updated_at",
	)
	assertSchemaStringEnum(t, sipDomain.Properties["rtp_profile"], "rtpengine", "direct", "coturn")

	sipListResp := spec.Components.Schemas["CcSipDomainListResponse"]
	assertRequired(t, sipListResp.Required, "items")
	if sipListResp.Properties["items"].Items == nil || sipListResp.Properties["items"].Items.Ref != "#/components/schemas/CcSipDomain" {
		t.Fatalf("CcSipDomainListResponse.items item ref = %#v, want CcSipDomain", sipListResp.Properties["items"].Items)
	}

	tenantSipResp := spec.Components.Schemas["CcTenantSipDomainResponse"]
	assertRequired(t, tenantSipResp.Required, "domain", "active_calls")
	assertPropertyType(t, tenantSipResp, "active_calls", "integer")
	if len(tenantSipResp.Properties["domain"].AnyOf) != 2 ||
		tenantSipResp.Properties["domain"].AnyOf[0].Ref != "#/components/schemas/CcSipDomain" ||
		tenantSipResp.Properties["domain"].AnyOf[1].Type != "null" {
		t.Fatalf("CcTenantSipDomainResponse.domain = %#v, want nullable CcSipDomain", tenantSipResp.Properties["domain"])
	}

	saveSipReq := spec.Components.Schemas["CcSipDomainSaveRequest"]
	assertRequired(t, saveSipReq.Required, "domain", "max_concurrent_calls", "max_registrations")
	assertNotRequired(t, saveSipReq.Required, "display_name", "sbc_wss_url", "rtp_profile", "enabled")
	assertSchemaMinimum(t, saveSipReq.Properties["max_concurrent_calls"], 1)
	assertSchemaMinimum(t, saveSipReq.Properties["max_registrations"], 1)
	assertSchemaStringEnum(t, saveSipReq.Properties["rtp_profile"], "rtpengine", "direct", "coturn")

	sipResp := spec.Components.Schemas["CcSipDomainResponse"]
	assertRequired(t, sipResp.Required, "domain")
	if sipResp.Properties["domain"].Ref != "#/components/schemas/CcSipDomain" {
		t.Fatalf("CcSipDomainResponse.domain ref = %q, want CcSipDomain", sipResp.Properties["domain"].Ref)
	}
}

func TestCcPhase4VoicebotSchemas(t *testing.T) {
	spec := BuildSpec([]gin.RouteInfo{
		{Method: "GET", Path: "/api/v1/cc/voicebots"},
		{Method: "POST", Path: "/api/v1/cc/voicebots"},
		{Method: "PUT", Path: "/api/v1/cc/voicebots/:id"},
		{Method: "DELETE", Path: "/api/v1/cc/voicebots/:id"},
		{Method: "POST", Path: "/api/v1/cc/calls/:uuid/voicebot/start"},
		{Method: "POST", Path: "/api/v1/cc/calls/:uuid/voicebot/stop"},
		{Method: "POST", Path: "/api/v1/cc/calls/:uuid/voicebot/handoff"},
		{Method: "POST", Path: "/api/v1/cc/calls/:uuid/voicebot/turn"},
		{Method: "GET", Path: "/api/v1/cc/calls/:uuid/voicebot/session"},
		{Method: "GET", Path: "/api/v1/cc/voicebot/sessions"},
		{Method: "GET", Path: "/api/v1/cc/voicebot/sessions/:id"},
		{Method: "GET", Path: "/api/v1/cc/internal/voice-stream"},
	}, Options{})

	checks := []struct {
		method      string
		path        string
		wantReqRef  string
		wantOptBody bool
		wantResRef  string
		want404     bool
		want503     bool
	}{
		{"get", "/api/v1/cc/voicebots", "", false, "#/components/schemas/CcVoicebotListResponseEnvelope", false, false},
		{"post", "/api/v1/cc/voicebots", "#/components/schemas/CcVoicebotSaveRequest", false, "#/components/schemas/CcVoicebotResponseEnvelope", false, false},
		{"put", "/api/v1/cc/voicebots/{id}", "#/components/schemas/CcVoicebotUpdateRequest", false, "#/components/schemas/CcVoicebotResponseEnvelope", true, false},
		{"delete", "/api/v1/cc/voicebots/{id}", "", false, "#/components/schemas/DeletedResultEnvelope", true, false},
		{"post", "/api/v1/cc/calls/{uuid}/voicebot/start", "#/components/schemas/CcVoicebotStartRequest", false, "#/components/schemas/CcVoicebotSessionResponseEnvelope", true, true},
		{"post", "/api/v1/cc/calls/{uuid}/voicebot/stop", "#/components/schemas/CcVoicebotStopRequest", true, "#/components/schemas/CcVoicebotSessionResponseEnvelope", true, false},
		{"post", "/api/v1/cc/calls/{uuid}/voicebot/handoff", "#/components/schemas/CcVoicebotHandoffRequest", true, "#/components/schemas/CcVoicebotHandoffResponseEnvelope", true, false},
		{"post", "/api/v1/cc/calls/{uuid}/voicebot/turn", "#/components/schemas/CcVoicebotTurnRequest", false, "#/components/schemas/CcVoicebotTurnResponseEnvelope", true, false},
		{"get", "/api/v1/cc/calls/{uuid}/voicebot/session", "", false, "#/components/schemas/CcVoicebotCallSessionResponseEnvelope", false, false},
		{"get", "/api/v1/cc/voicebot/sessions", "", false, "#/components/schemas/CcVoicebotSessionListResponseEnvelope", false, false},
		{"get", "/api/v1/cc/voicebot/sessions/{id}", "", false, "#/components/schemas/CcVoicebotSessionResponseEnvelope", true, false},
	}

	for _, tc := range checks {
		op, ok := spec.Paths[tc.path][tc.method]
		if !ok {
			t.Fatalf("missing operation %s %s", tc.method, tc.path)
		}
		if len(op.Security) == 0 {
			t.Fatalf("protected Phase 4 route %s %s missing BearerAuth security", tc.method, tc.path)
		}
		if tc.wantReqRef != "" {
			assertJSONRequestRef(t, op, tc.wantReqRef)
			if tc.wantOptBody && op.RequestBody.Required {
				t.Fatalf("%s %s requestBody should be optional", tc.method, tc.path)
			}
			if !tc.wantOptBody && !op.RequestBody.Required {
				t.Fatalf("%s %s requestBody should be required", tc.method, tc.path)
			}
		} else if op.RequestBody != nil {
			t.Fatalf("%s %s should not declare a requestBody", tc.method, tc.path)
		}
		assertJSONResponseRef(t, op, tc.wantResRef)
		if tc.want404 {
			assertJSONResponseRefAtStatus(t, op, "404", "#/components/schemas/ApiResponse")
		}
		if tc.want503 {
			assertJSONResponseRefAtStatus(t, op, "503", "#/components/schemas/ApiResponse")
		}
	}

	sessionsOp := spec.Paths["/api/v1/cc/voicebot/sessions"]["get"]
	for _, qp := range []struct {
		name     string
		wantType string
	}{
		{"bot_id", "integer"},
		{"status", "string"},
		{"call_id", "string"},
		{"page", "integer"},
		{"page_size", "integer"},
	} {
		if got := queryParameter(t, sessionsOp, qp.name).Schema.Type; got != qp.wantType {
			t.Fatalf("voicebot/sessions %s query type = %q, want %q", qp.name, got, qp.wantType)
		}
	}

	voicebot := spec.Components.Schemas["CcVoicebot"]
	assertRequired(t, voicebot.Required, "id", "tenant_id", "code", "name", "asr_provider", "barge_in_enabled", "handoff_queue_id", "auto_create_ticket", "enabled")
	assertSchemaStringEnum(t, voicebot.Properties["asr_provider"], "chunked_http", "funasr", "openai_realtime")

	saveReq := spec.Components.Schemas["CcVoicebotSaveRequest"]
	assertRequired(t, saveReq.Required, "name")
	assertNotRequired(t, saveReq.Required, "code", "agent_id", "model_id", "enabled")

	updateReq := spec.Components.Schemas["CcVoicebotUpdateRequest"]
	if len(updateReq.Required) != 0 {
		t.Fatalf("CcVoicebotUpdateRequest.Required = %#v, want empty for partial updates", updateReq.Required)
	}

	session := spec.Components.Schemas["CcVoicebotSession"]
	assertRequired(t, session.Required, "id", "tenant_id", "call_id", "bot_id", "status", "turn_count", "barge_in_count", "tool_calls", "turns", "started_at")
	assertNotRequired(t, session.Required, "ended_at")
	assertSchemaStringEnum(t, session.Properties["status"], "active", "completed", "handed_off", "failed")
	if session.Properties["tool_calls"].Items == nil || session.Properties["tool_calls"].Items.Ref != "#/components/schemas/CcVoicebotToolCall" {
		t.Fatalf("CcVoicebotSession.tool_calls item ref = %#v, want CcVoicebotToolCall", session.Properties["tool_calls"].Items)
	}
	if session.Properties["turns"].Items == nil || session.Properties["turns"].Items.Ref != "#/components/schemas/CcVoicebotTurn" {
		t.Fatalf("CcVoicebotSession.turns item ref = %#v, want CcVoicebotTurn", session.Properties["turns"].Items)
	}

	callSessionResp := spec.Components.Schemas["CcVoicebotCallSessionResponse"]
	if len(callSessionResp.Properties["session"].AnyOf) != 2 ||
		callSessionResp.Properties["session"].AnyOf[0].Ref != "#/components/schemas/CcVoicebotSession" ||
		callSessionResp.Properties["session"].AnyOf[1].Type != "null" {
		t.Fatalf("CcVoicebotCallSessionResponse.session = %#v, want nullable CcVoicebotSession", callSessionResp.Properties["session"])
	}

	sessionListResp := spec.Components.Schemas["CcVoicebotSessionListResponse"]
	assertRequired(t, sessionListResp.Required, "items", "total", "page", "page_size")
	if sessionListResp.Properties["items"].Items == nil || sessionListResp.Properties["items"].Items.Ref != "#/components/schemas/CcVoicebotSession" {
		t.Fatalf("CcVoicebotSessionListResponse.items item ref = %#v, want CcVoicebotSession", sessionListResp.Properties["items"].Items)
	}

	assertSchemaStringEnum(t, spec.Components.Schemas["CcVoiceStreamStartRequest"].Properties["mode"], "live", "amd", "bot")
	assertSchemaStringEnum(t, queryParameter(t, spec.Paths["/api/v1/cc/internal/voice-stream"]["get"], "mode").Schema, "live", "amd", "bot")
}

func assertSchemaStringEnum(t *testing.T, schema Schema, want ...string) {
	t.Helper()
	encoded, err := json.Marshal(schema)
	if err != nil {
		t.Fatalf("marshal schema: %v", err)
	}
	var document struct {
		Enum []string `json:"enum"`
	}
	if err := json.Unmarshal(encoded, &document); err != nil {
		t.Fatalf("unmarshal schema enum: %v", err)
	}
	if len(document.Enum) != len(want) {
		t.Fatalf("schema enum = %#v, want %#v", document.Enum, want)
	}
	for i := range want {
		if document.Enum[i] != want[i] {
			t.Fatalf("schema enum = %#v, want %#v", document.Enum, want)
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
