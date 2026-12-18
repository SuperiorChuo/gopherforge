package openapi

import (
	"regexp"
	"sort"
	"strings"
	"unicode"

	"github.com/gin-gonic/gin"
)

type Options struct {
	Title   string
	Version string
	Server  string
}

type Spec struct {
	OpenAPI    string                          `json:"openapi"`
	Info       Info                            `json:"info"`
	Servers    []Server                        `json:"servers,omitempty"`
	Tags       []Tag                           `json:"tags,omitempty"`
	Paths      map[string]map[string]Operation `json:"paths"`
	Components Components                      `json:"components"`
}

type Tag struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

type Info struct {
	Title       string `json:"title"`
	Description string `json:"description,omitempty"`
	Version     string `json:"version"`
}

type Server struct {
	URL string `json:"url"`
}

type Components struct {
	Schemas         map[string]Schema         `json:"schemas"`
	SecuritySchemes map[string]SecurityScheme `json:"securitySchemes"`
}

type SecurityScheme struct {
	Type         string `json:"type"`
	Scheme       string `json:"scheme,omitempty"`
	BearerFormat string `json:"bearerFormat,omitempty"`
}

type Operation struct {
	Tags        []string              `json:"tags,omitempty"`
	Summary     string                `json:"summary,omitempty"`
	OperationID string                `json:"operationId,omitempty"`
	Security    []map[string][]string `json:"security,omitempty"`
	Parameters  []Parameter           `json:"parameters,omitempty"`
	RequestBody *RequestBody          `json:"requestBody,omitempty"`
	Responses   map[string]Response   `json:"responses"`
	XWebSocket  bool                  `json:"x-websocket,omitempty"`
}

type Parameter struct {
	Name     string `json:"name"`
	In       string `json:"in"`
	Required bool   `json:"required"`
	Schema   Schema `json:"schema"`
}

type RequestBody struct {
	Required bool                 `json:"required"`
	Content  map[string]MediaType `json:"content"`
}

type Response struct {
	Description string               `json:"description"`
	Content     map[string]MediaType `json:"content,omitempty"`
}

type MediaType struct {
	Schema Schema `json:"schema"`
}

type Schema struct {
	Ref                  string            `json:"$ref,omitempty"`
	Type                 string            `json:"type,omitempty"`
	AnyOf                []Schema          `json:"anyOf,omitempty"`
	Format               string            `json:"format,omitempty"`
	Description          string            `json:"description,omitempty"`
	Required             []string          `json:"required,omitempty"`
	Enum                 any               `json:"enum,omitempty"`
	Minimum              *int              `json:"minimum,omitempty"`
	Properties           map[string]Schema `json:"properties,omitempty"`
	Items                *Schema           `json:"items,omitempty"`
	AdditionalProperties any               `json:"additionalProperties,omitempty"`
}

const DefaultSpecVersion = "2.3.0"

func BuildSpec(routes []gin.RouteInfo, opts Options) Spec {
	title := strings.TrimSpace(opts.Title)
	if title == "" {
		title = "GopherForge Platform API"
	}
	version := strings.TrimSpace(opts.Version)
	if version == "" {
		version = DefaultSpecVersion
	}

	spec := Spec{
		OpenAPI: "3.1.0",
		Info: Info{
			Title:       title,
			Description: "Unified OpenAPI 3.1 specification aggregating GopherForge core platform modules and horizontal engines.",
			Version:     version,
		},
		Paths: make(map[string]map[string]Operation),
		Components: Components{
			Schemas: map[string]Schema{
				"ApiResponse": {
					Type: "object",
					Required: []string{
						"code",
						"message",
					},
					Properties: map[string]Schema{
						"code":    {Type: "integer"},
						"message": {Type: "string"},
						"error_code": {
							Type:        "string",
							Description: "Stable machine-readable error code, present on error responses",
						},
						"data": {
							Description:          "Business response data",
							AdditionalProperties: true,
						},
					},
				},
			},
			SecuritySchemes: map[string]SecurityScheme{
				"BearerAuth": {
					Type:         "http",
					Scheme:       "bearer",
					BearerFormat: "JWT",
				},
			},
		},
	}
	for name, schema := range coreSchemas() {
		spec.Components.Schemas[name] = schema
	}
	if strings.TrimSpace(opts.Server) != "" {
		spec.Servers = []Server{{URL: strings.TrimRight(opts.Server, "/")}}
	}

	sort.Slice(routes, func(i, j int) bool {
		if routes[i].Path == routes[j].Path {
			return routes[i].Method < routes[j].Method
		}
		return routes[i].Path < routes[j].Path
	})

	seenTags := make(map[string]struct{})
	for _, route := range routes {
		if !shouldDocumentPath(route.Path) {
			continue
		}

		path := NormalizeGinPath(route.Path)
		method := strings.ToLower(route.Method)
		if spec.Paths[path] == nil {
			spec.Paths[path] = make(map[string]Operation)
		}
		if _, exists := spec.Paths[path][method]; exists {
			continue
		}
		op := buildOperation(route.Method, path)
		spec.Paths[path][method] = op
		for _, tag := range op.Tags {
			seenTags[tag] = struct{}{}
		}
	}

	spec.Tags = buildTagList(seenTags)

	return spec
}

func shouldDocumentPath(path string) bool {
	if strings.HasPrefix(path, "/api/v1/") || path == "/api/v1" {
		return true
	}
	if strings.HasPrefix(path, "/.well-known/") || path == "/im/ws" {
		return true
	}
	return false
}

func buildTagList(seen map[string]struct{}) []Tag {
	descriptions := map[string]string{
		"common":   "Health probes, Prometheus metrics, OpenAPI docs, and IP lookup",
		"auth":     "Authentication, sessions, MFA/TOTP, password reset, and OAuth2/OIDC",
		"identity": "Users, roles, permissions, departments, posts, tenants, and packages",
		"system":   "Menus, dicts, settings, notices, SMS, webhooks, edge TLS certs, and codegen",
		"audit":    "Login logs, operation logs, audit trail, security events, and online sessions",
		"file":     "File upload, chunked upload, presigned direct transfer, and storage",
		"monitor":  "Server/DB/Redis telemetry, gateway policies, alert rules, and scheduled jobs",
		"ai":       "AI models, usage, quotas, RAG knowledge base, chat, and Agent Kernel",
		"notify":   "User inbox, notification templates, multi-channel delivery, and outbox",
		"bpm":      "Workflow definitions, approvals, tasks, instances, and CC records",
		"im":       "Customer support desk, visitor widget, skill groups, and WebSocket",
		"ticket":   "Service desk tickets, comments, SLA tracking, and lifecycle events",
		"cc":       "Call center, FreeSWITCH control, billing, risk control, and QA",
	}
	names := make([]string, 0, len(seen))
	for name := range seen {
		names = append(names, name)
	}
	sort.Strings(names)
	tags := make([]Tag, 0, len(names))
	for _, name := range names {
		tags = append(tags, Tag{Name: name, Description: descriptions[name]})
	}
	return tags
}

func NormalizeGinPath(path string) string {
	parts := strings.Split(path, "/")
	for i, part := range parts {
		if strings.HasPrefix(part, ":") || strings.HasPrefix(part, "*") {
			name := strings.TrimLeft(part, ":*")
			parts[i] = "{" + name + "}"
		}
	}
	return strings.Join(parts, "/")
}

func buildOperation(method, path string) Operation {
	contract, hasContract := contractFor(method, path)
	op := Operation{
		Tags:        []string{tagForPath(path)},
		Summary:     summaryFor(method, path),
		OperationID: operationID(method, path),
		Parameters:  pathParameters(path),
		Responses: map[string]Response{
			"200": jsonResponse("Request succeeded", Schema{Ref: "#/components/schemas/ApiResponse"}),
			"400": jsonResponse("Invalid request parameters", Schema{Ref: "#/components/schemas/ApiResponse"}),
			"401": jsonResponse("Unauthenticated or session expired", Schema{Ref: "#/components/schemas/ApiResponse"}),
			"500": jsonResponse("Internal server error", Schema{Ref: "#/components/schemas/ApiResponse"}),
		},
	}
	if !isPublicRoute(method, path) {
		op.Security = []map[string][]string{{"BearerAuth": {}}}
	}
	if strings.HasPrefix(path, "/api/v1/monitor/") {
		op.Responses["403"] = jsonResponse("Insufficient permissions", refSchema("ApiResponse"))
	}
	if hasContract && len(contract.QueryParams) > 0 {
		op.Parameters = append(op.Parameters, contract.QueryParams...)
	}
	if hasContract && contract.RequestSchema != "" {
		reqContentType := contract.RequestContentType
		if reqContentType == "" {
			reqContentType = "application/json"
		}
		op.RequestBody = mediaRequestBody(reqContentType, refSchema(contract.RequestSchema), !contract.OptionalRequestBody)
	} else if hasJSONRequestBody(method, path) && (!hasContract || !contract.NoRequestBody) {
		op.RequestBody = &RequestBody{
			Required: true,
			Content: map[string]MediaType{
				"application/json": {Schema: Schema{Type: "object", AdditionalProperties: true}},
			},
		}
	}
	if hasContract && contract.ResponseSchema != "" {
		respDesc := contract.ResponseDescription
		if respDesc == "" {
			respDesc = "Request succeeded"
		}
		respContentType := contract.ResponseContentType
		if respContentType == "" {
			respContentType = "application/json"
		}
		op.Responses["200"] = mediaResponse(respContentType, respDesc, refSchema(contract.ResponseSchema))
	}
	if hasContract && contract.UnavailableResponse {
		op.Responses["503"] = jsonResponse("Monitor dependency unavailable", refSchema("ApiResponse"))
	}
	if hasContract && contract.NotFoundResponse {
		op.Responses["404"] = jsonResponse("Resource not found", refSchema("ApiResponse"))
	}
	if isWebSocketRoute(path) {
		op.XWebSocket = true
	}
	if path == "/api/v1/metrics" {
		op.Responses["200"] = Response{
			Description: "Prometheus metrics text",
			Content: map[string]MediaType{
				"text/plain": {Schema: Schema{Type: "string"}},
			},
		}
	}
	if path == "/api/v1/docs" {
		op.Responses["200"] = Response{
			Description: "Interactive OpenAPI documentation HTML",
			Content: map[string]MediaType{
				"text/html": {Schema: Schema{Type: "string"}},
			},
		}
	}
	return op
}

func isWebSocketRoute(path string) bool {
	return path == "/im/ws" ||
		path == "/api/v1/cc/ws" ||
		path == "/api/v1/cc/internal/voice-stream" ||
		path == "/api/v1/notify/ws" ||
		strings.HasSuffix(path, "/ws")
}

func mediaRequestBody(contentType string, schema Schema, required bool) *RequestBody {
	return &RequestBody{
		Required: required,
		Content: map[string]MediaType{
			contentType: {Schema: schema},
		},
	}
}

func mediaResponse(contentType, description string, schema Schema) Response {
	return Response{
		Description: description,
		Content: map[string]MediaType{
			contentType: {Schema: schema},
		},
	}
}

func jsonResponse(description string, schema Schema) Response {
	return mediaResponse("application/json", description, schema)
}

func hasJSONRequestBody(method, path string) bool {
	switch strings.ToUpper(method) {
	case "POST", "PUT", "PATCH":
		return true
	default:
		return false
	}
}

func isPublicRoute(method, path string) bool {
	publicExact := map[string]struct{}{
		"/api/v1/health":                                  {},
		"/api/v1/metrics":                                 {},
		"/api/v1/openapi.json":                            {},
		"/api/v1/docs":                                    {},
		"/api/v1/login":                                   {},
		"/api/v1/register":                                {},
		"/api/v1/refresh":                                 {},
		"/api/v1/captcha":                                 {},
		"/api/v1/password/forgot":                         {},
		"/api/v1/password/reset":                          {},
		"/api/v1/auth/login":                              {},
		"/api/v1/auth/register":                           {},
		"/api/v1/auth/captcha":                            {},
		"/api/v1/auth/refresh":                            {},
		"/api/v1/auth/forgot-password":                    {},
		"/api/v1/auth/reset-password":                     {},
		"/api/v1/auth/passkeys/status":                    {},
		"/api/v1/auth/sso/providers":                      {},
		"/api/v1/oauth/providers":                         {},
		"/api/v1/oauth/token":                             {},
		"/api/v1/oauth/jwks":                              {},
		"/api/v1/oauth2/.well-known/openid-configuration": {},
		"/api/v1/oauth2/jwks":                             {},
		"/api/v1/oauth2/token":                            {},
		"/api/v1/oauth2/introspect":                       {},
		"/api/v1/oauth2/revoke":                           {},
		"/api/v1/oauth2/logout":                           {},
		"/api/v1/oauth2/device_authorization":             {},
		"/api/v1/cc/webhook":                              {},
		"/api/v1/cc/cdr":                                  {},
		"/api/v1/cc/cid":                                  {},
	}
	if _, ok := publicExact[path]; ok {
		return true
	}

	if strings.HasPrefix(path, "/api/v1/auth/sso/") &&
		!strings.HasPrefix(path, "/api/v1/auth/sso/admin/") &&
		(strings.HasSuffix(path, "/authorize") || strings.HasSuffix(path, "/callback")) {
		return true
	}

	publicPrefixes := []string{
		"/api/v1/health/",
		"/api/v1/metrics/",
		"/api/v1/ip/",
		"/api/v1/login/",
		"/api/v1/captcha/",
		"/api/v1/auth/login/",
		"/api/v1/auth/oauth/",
		"/api/v1/auth/otp/",
		"/api/v1/auth/passkeys/login/",
		"/api/v1/auth/passkeys/2fa/",
		"/api/v1/oauth/github/",
		"/api/v1/oauth/wechat/",
		"/api/v1/oauth2/.well-known/",
		"/api/v1/im/widget/",
		"/api/v1/im/visitor/",
		"/api/v1/im/health/",
		"/api/v1/bpm/health/",
		"/api/v1/notify/health/",
		"/api/v1/ticket/health/",
		"/api/v1/cc/health/",
		"/.well-known/",
	}
	for _, prefix := range publicPrefixes {
		if strings.HasPrefix(path, prefix) {
			return true
		}
	}
	_ = method
	return false
}

func tagForPath(path string) string {
	if strings.HasPrefix(path, "/.well-known/") {
		return "auth"
	}
	if strings.HasPrefix(path, "/im/") {
		return "im"
	}
	trimmed := strings.TrimPrefix(path, "/api/v1/")
	segment := strings.Split(trimmed, "/")[0]
	if segment == "" {
		return "api"
	}
	switch segment {
	case "health", "ip", "metrics", "openapi.json", "docs":
		return "common"
	case "auth", "login", "logout", "captcha", "oauth", "oauth2":
		return "auth"
	case "users", "roles", "permissions", "departments", "posts", "tenants", "tenant-packages":
		return "identity"
	case "logs", "audit-logs", "login-logs", "operation-logs", "security-events", "login-risk-events", "login-security", "online-users":
		return "audit"
	case "files":
		return "file"
	case "monitor":
		return "monitor"
	case "ai":
		return "ai"
	case "notify":
		return "notify"
	case "bpm":
		return "bpm"
	case "im":
		return "im"
	case "ticket":
		return "ticket"
	case "cc":
		return "cc"
	default:
		return "system"
	}
}

func summaryFor(method, path string) string {
	return strings.ToUpper(method) + " " + path
}

var nonIdentifierChars = regexp.MustCompile(`[^A-Za-z0-9]+`)

func operationID(method, path string) string {
	parts := nonIdentifierChars.Split(strings.Trim(path, "/"), -1)
	values := make([]string, 0, len(parts)+1)
	values = append(values, strings.ToLower(method))
	for _, part := range parts {
		if part == "" {
			continue
		}
		values = append(values, titleIdentifierPart(part))
	}
	return strings.Join(values, "")
}

func titleIdentifierPart(value string) string {
	value = strings.ToLower(value)
	runes := []rune(value)
	if len(runes) == 0 {
		return ""
	}
	runes[0] = unicode.ToUpper(runes[0])
	return string(runes)
}

func pathParameters(path string) []Parameter {
	matches := regexp.MustCompile(`\{([^}]+)\}`).FindAllStringSubmatch(path, -1)
	params := make([]Parameter, 0, len(matches))
	for _, match := range matches {
		params = append(params, Parameter{
			Name:     match[1],
			In:       "path",
			Required: true,
			Schema:   pathParamSchema(match[1]),
		})
	}
	return params
}

func pathParamSchema(name string) Schema {
	switch name {
	case "id", "user_id":
		return Schema{Type: "integer", Format: "int64"}
	default:
		return Schema{Type: "string"}
	}
}
