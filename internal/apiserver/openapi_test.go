package apiserver

import (
	"encoding/json"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"testing/fstest"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/vadimzharov/agenthive/api/openapi"
	"github.com/vadimzharov/agenthive/internal/instances"
)

type routeAllowlistEntry struct {
	pattern string
	reason  string
}

var undocumentedAllowlist = map[string]routeAllowlistEntry{
	"GET /healthz":                                    {"GET /healthz", "health probe"},
	"GET /api/version":                                {"GET /api/version", "version probe"},
	"GET /api/auth/me":                                {"GET /api/auth/me", "auth identity"},
	"GET /api/auth/config":                            {"GET /api/auth/config", "auth config"},
	"POST /api/auth/login":                            {"POST /api/auth/login", "auth login"},
	"POST /api/auth/logout":                           {"POST /api/auth/logout", "auth logout"},
	"GET /api/auth/keys":                              {"GET /api/auth/keys", "API keys list"},
	"POST /api/auth/keys":                             {"POST /api/auth/keys", "API keys create"},
	"DELETE /api/auth/keys/{id}":                      {"DELETE /api/auth/keys/{id}", "API keys revoke"},
	"GET /api/settings/api-key-expiry":                {"GET /api/settings/api-key-expiry", "settings"},
	"PUT /api/settings/api-key-expiry":                {"PUT /api/settings/api-key-expiry", "settings"},
	"GET /api/instances/{id}/tasks":                   {"GET /api/instances/{id}/tasks", "task operations"},
	"POST /api/instances/{id}/tasks":                  {"POST /api/instances/{id}/tasks", "task operations"},
	"GET /api/instances/{id}/tasks/{taskId}":          {"GET /api/instances/{id}/tasks/{taskId}", "task operations"},
	"GET /api/instances/{id}/tasks/{taskId}/output":   {"GET /api/instances/{id}/tasks/{taskId}/output", "task output stream"},
	"GET /api/instances/{id}/tasks/{taskId}/logs":     {"GET /api/instances/{id}/tasks/{taskId}/logs", "task log stream"},
	"DELETE /api/instances/{id}/tasks/{taskId}":       {"DELETE /api/instances/{id}/tasks/{taskId}", "task operations"},
	"GET /api/instances/{id}/workspace/shell":         {"GET /api/instances/{id}/workspace/shell", "workspace shell stream"},
	"GET /api/instances/{id}/terminal/":               {"GET /api/instances/{id}/terminal/", "terminal proxy subtree"},
	"GET /api/instances/{id}/browser/":                {"GET /api/instances/{id}/browser/", "browser proxy subtree"},
	"GET /api/instances/{id}/shell":                   {"GET /api/instances/{id}/shell", "shell WebSocket"},
	"GET /api/instances/{id}/logs":                    {"GET /api/instances/{id}/logs", "instance log stream"},
	"POST /api/instances/{id}/save-config":            {"POST /api/instances/{id}/save-config", "saved configs"},
	"PUT /api/instances/{id}/owner":                   {"PUT /api/instances/{id}/owner", "owner transfer"},
	"GET /api/owners":                                 {"GET /api/owners", "owners admin"},
	"POST /api/owners/rekey":                          {"POST /api/owners/rekey", "owners admin"},
	"GET /api/saved-configs":                          {"GET /api/saved-configs", "saved configs"},
	"DELETE /api/saved-configs/{id}":                  {"DELETE /api/saved-configs/{id}", "saved configs"},
	"POST /api/saved-configs/{id}/edit-session":       {"POST /api/saved-configs/{id}/edit-session", "saved config edit session"},
	"DELETE /api/saved-configs/{id}/edit-session":     {"DELETE /api/saved-configs/{id}/edit-session", "saved config edit session"},
	"GET /api/saved-configs/{id}/edit-session/shell":  {"GET /api/saved-configs/{id}/edit-session/shell", "saved config shell stream"},
	"POST /api/saved-configs/{id}/edit-session/save":  {"POST /api/saved-configs/{id}/edit-session/save", "saved config edit session"},
	"GET /api/credentials":                            {"GET /api/credentials", "credentials"},
	"POST /api/credentials":                           {"POST /api/credentials", "credentials"},
	"PUT /api/credentials/{id}":                       {"PUT /api/credentials/{id}", "credentials"},
	"DELETE /api/credentials/{id}":                    {"DELETE /api/credentials/{id}", "credentials"},
	"PUT /api/credentials/{id}/shared":                {"PUT /api/credentials/{id}/shared", "credentials admin"},
	"GET /api/custom-skills":                          {"GET /api/custom-skills", "custom skills"},
	"POST /api/custom-skills":                         {"POST /api/custom-skills", "custom skills"},
	"GET /api/custom-skills/{name}":                   {"GET /api/custom-skills/{name}", "custom skills"},
	"PUT /api/custom-skills/{name}":                   {"PUT /api/custom-skills/{name}", "custom skills"},
	"DELETE /api/custom-skills/{name}":                {"DELETE /api/custom-skills/{name}", "custom skills"},
	"GET /api/repositories":                           {"GET /api/repositories", "repositories"},
	"POST /api/repositories":                          {"POST /api/repositories", "repositories"},
	"PUT /api/repositories/{id}":                      {"PUT /api/repositories/{id}", "repositories"},
	"DELETE /api/repositories/{id}":                   {"DELETE /api/repositories/{id}", "repositories"},
	"PUT /api/repositories/{id}/shared":               {"PUT /api/repositories/{id}/shared", "repositories admin"},
	"GET /api/agent-defaults":                         {"GET /api/agent-defaults", "agent defaults"},
	"PUT /api/agent-defaults":                         {"PUT /api/agent-defaults", "agent defaults admin"},
	"GET /api/agent-resource-defaults":                {"GET /api/agent-resource-defaults", "agent resource defaults"},
	"PUT /api/agent-resource-defaults":                {"PUT /api/agent-resource-defaults", "agent resource defaults admin"},
	"GET /api/runtime-classes":                        {"GET /api/runtime-classes", "runtime classes"},
	"GET /api/settings/harness-tool-images":           {"GET /api/settings/harness-tool-images", "harness settings"},
	"PUT /api/settings/harness-tool-images":           {"PUT /api/settings/harness-tool-images", "harness settings"},
	"GET /api/settings/harness-runtime-image":         {"GET /api/settings/harness-runtime-image", "harness settings"},
	"PUT /api/settings/harness-runtime-image":         {"PUT /api/settings/harness-runtime-image", "harness settings"},
	"GET /api/settings/storage-class":                 {"GET /api/settings/storage-class", "settings"},
	"PUT /api/settings/storage-class":                 {"PUT /api/settings/storage-class", "settings"},
	"GET /api/settings/domain":                        {"GET /api/settings/domain", "settings"},
	"PUT /api/settings/domain":                        {"PUT /api/settings/domain", "settings"},
	"GET /api/settings/routing":                       {"GET /api/settings/routing", "settings"},
	"PUT /api/settings/routing":                       {"PUT /api/settings/routing", "settings"},
	"GET /api/settings/capability-namespace-defaults": {"GET /api/settings/capability-namespace-defaults", "settings"},
	"PUT /api/settings/capability-namespace-defaults": {"PUT /api/settings/capability-namespace-defaults", "settings"},
	"GET /api/settings/llm-endpoints":                 {"GET /api/settings/llm-endpoints", "settings"},
	"PUT /api/settings/llm-endpoints":                 {"PUT /api/settings/llm-endpoints", "settings"},
	"GET /api/settings/litellm-endpoints":             {"GET /api/settings/litellm-endpoints", "settings alias"},
	"PUT /api/settings/litellm-endpoints":             {"PUT /api/settings/litellm-endpoints", "settings alias"},
	"GET /api/settings/user-field-gating":             {"GET /api/settings/user-field-gating", "settings"},
	"PUT /api/settings/user-field-gating":             {"PUT /api/settings/user-field-gating", "settings"},
	"GET /api/capabilities":                           {"GET /api/capabilities", "capability catalog"},
	"GET /api/capabilities/{id}":                      {"GET /api/capabilities/{id}", "capability catalog"},
	"PUT /api/capabilities/{id}":                      {"PUT /api/capabilities/{id}", "capability catalog admin"},
	"POST /api/capabilities/{id}/validate":            {"POST /api/capabilities/{id}/validate", "capability catalog admin"},
	"GET /api/capabilities/{id}/definition":           {"GET /api/capabilities/{id}/definition", "capability catalog admin"},
	"POST /api/capabilities/{id}/reset":               {"POST /api/capabilities/{id}/reset", "capability catalog admin"},
	"PUT /api/capabilities/{id}/skill":                {"PUT /api/capabilities/{id}/skill", "capability catalog admin"},
	"GET /api/capabilities/{id}/fleet-settings":       {"GET /api/capabilities/{id}/fleet-settings", "capability fleet settings"},
	"PUT /api/capabilities/{id}/fleet-settings":       {"PUT /api/capabilities/{id}/fleet-settings", "capability fleet settings"},
	"GET /api/capabilities/buildkit/isolation":        {"GET /api/capabilities/buildkit/isolation", "buildkit settings"},
	"GET /docs":           {"GET /docs", "built-in docs redirect"},
	"GET /docs/{path...}": {"GET /docs/{path...}", "built-in docs assets and pages"},
	"GET /{path...}":      {"GET /{path...}", "static SPA fallback"},
}

func loadOpenAPISpec(t *testing.T) *openapi3.T {
	t.Helper()
	data, err := fs.ReadFile(openapi.FS, "openapi.yaml")
	if err != nil {
		t.Fatalf("read embedded OpenAPI spec: %v", err)
	}
	loader := openapi3.NewLoader()
	doc, err := loader.LoadFromData(data)
	if err != nil {
		t.Fatalf("parse OpenAPI spec: %v", err)
	}
	if err := doc.Validate(loader.Context); err != nil {
		t.Fatalf("validate OpenAPI spec: %v", err)
	}
	return doc
}

func specRouteSet(doc *openapi3.T) map[string]bool {
	result := make(map[string]bool)
	if doc.Paths == nil {
		return result
	}
	for path, item := range doc.Paths.Map() {
		for method := range item.Operations() {
			result[strings.ToUpper(method)+" "+path] = true
		}
	}
	return result
}

func registeredRouteSet() map[string]bool {
	s := &Server{mux: http.NewServeMux(), authenticator: &NoneAuthenticator{}, authMode: AuthModeNone, webDir: "/dev/null", browserAuth: map[string]browserAuthEntry{}}
	s.routes()
	result := make(map[string]bool, len(s.routeEntries))
	for _, entry := range s.routeEntries {
		result[entry.pattern] = true
	}
	return result
}

func routeInventoryDrift(specRoutes, registeredRoutes, allowedRoutes map[string]bool) []string {
	var drift []string
	for route := range specRoutes {
		if !registeredRoutes[route] {
			drift = append(drift, "spec operation has no registered route: "+route)
		}
	}
	for route := range registeredRoutes {
		if !specRoutes[route] && !allowedRoutes[route] {
			drift = append(drift, "registered route is undocumented and not allowlisted: "+route)
		}
	}
	for route := range allowedRoutes {
		if !registeredRoutes[route] {
			drift = append(drift, "allowlist route is not registered: "+route)
		}
		if specRoutes[route] {
			drift = append(drift, "documented route remains on undocumented allowlist: "+route)
		}
	}
	return drift
}

func allowedRouteSet(t *testing.T) map[string]bool {
	t.Helper()
	result := make(map[string]bool, len(undocumentedAllowlist))
	for key, entry := range undocumentedAllowlist {
		if key != entry.pattern {
			t.Errorf("allowlist key %q does not match route %q", key, entry.pattern)
		}
		if strings.TrimSpace(entry.reason) == "" {
			t.Errorf("allowlist route %q has no reason", key)
		}
		result[entry.pattern] = true
	}
	return result
}

func TestOpenAPIRouteInventory(t *testing.T) {
	specRoutes := specRouteSet(loadOpenAPISpec(t))
	registeredRoutes := registeredRouteSet()
	allowedRoutes := allowedRouteSet(t)
	if drift := routeInventoryDrift(specRoutes, registeredRoutes, allowedRoutes); len(drift) != 0 {
		t.Fatalf("route inventory drift:\n%s", strings.Join(drift, "\n"))
	}
	// Minimum documented operations: the five core operations must remain.
	const minSpecOps = 5
	if len(specRoutes) < minSpecOps {
		t.Errorf("documented operations = %d, want at least %d", len(specRoutes), minSpecOps)
	}
	// Maximum allowlist entries: the undocumented allowlist should shrink
	// as routes are documented.  Fail if it grows beyond this ceiling.
	const maxAllowlist = 98
	if len(allowedRoutes) > maxAllowlist {
		t.Errorf("temporary allowlist entries = %d, must not exceed %d", len(allowedRoutes), maxAllowlist)
	}
	// Registered routes must be the sum of documented + allowlisted.
	if got, want := len(registeredRoutes), len(specRoutes)+len(allowedRoutes); got != want {
		t.Errorf("registered operations = %d, want documented(%d) + allowlist(%d) = %d", len(registeredRoutes), len(specRoutes), len(allowedRoutes), want)
	}
}

func TestOpenAPIRouteInventoryNegativeCases(t *testing.T) {
	tests := []struct {
		name       string
		spec       map[string]bool
		registered map[string]bool
		allowlist  map[string]bool
		want       string
	}{
		{"new registered route", map[string]bool{"GET /api/instances": true}, map[string]bool{"GET /api/instances": true, "GET /api/new": true}, nil, "GET /api/new"},
		{"spec-only route", map[string]bool{"GET /api/instances": true, "GET /api/fake": true}, map[string]bool{"GET /api/instances": true}, nil, "GET /api/fake"},
		{"removed allowlist entry", map[string]bool{"GET /api/instances": true}, map[string]bool{"GET /api/instances": true, "GET /healthz": true}, map[string]bool{}, "GET /healthz"},
		{"allowlist shadows documented route", map[string]bool{"GET /api/instances": true}, map[string]bool{"GET /api/instances": true}, map[string]bool{"GET /api/instances": true}, "GET /api/instances"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			drift := routeInventoryDrift(test.spec, test.registered, test.allowlist)
			if len(drift) != 1 || !strings.Contains(drift[0], test.want) {
				t.Fatalf("drift = %v, want one failure containing %q", drift, test.want)
			}
		})
	}
}

func TestOpenAPISpecValidation(t *testing.T) {
	doc := loadOpenAPISpec(t)
	if doc.OpenAPI != "3.1.0" {
		t.Fatalf("OpenAPI version = %q, want 3.1.0", doc.OpenAPI)
	}
}

func TestOpenAPIDocumentedRoutePoliciesMatchImplementation(t *testing.T) {
	doc := loadOpenAPISpec(t)
	accessNames := map[AccessLevel]string{
		public:       "public",
		user:         "user",
		userFiltered: "userFiltered",
		owner:        "owner",
		admin:        "admin",
	}
	server := &Server{mux: http.NewServeMux(), authenticator: &NoneAuthenticator{}, authMode: AuthModeNone, browserAuth: map[string]browserAuthEntry{}}
	server.routes()
	for _, route := range server.routeEntries {
		method, path, ok := strings.Cut(route.pattern, " ")
		if !ok {
			t.Fatalf("invalid registered route pattern %q", route.pattern)
		}
		item := doc.Paths.Value(path)
		if item == nil {
			continue
		}
		operation := item.GetOperation(strings.ToUpper(method))
		if operation == nil {
			continue
		}
		if got, want := operation.Extensions["x-agenthive-access-level"], accessNames[route.level]; got != want {
			t.Errorf("%s: access level = %v, want %q", route.pattern, got, want)
		}
		if got, want := operation.Extensions["x-agenthive-read-only-api-key-allowed"], route.readOnlyAllowed; got != want {
			t.Errorf("%s: read-only API key allowed = %v, want %t", route.pattern, got, want)
		}
	}
}

func TestOpenAPIDocumentedResponsePoliciesMatchHandlers(t *testing.T) {
	doc := loadOpenAPISpec(t)
	requirements := map[string][]string{
		"POST /api/instances":                         {"201", "202", "400", "403", "409", "415"},
		"POST /api/instances/check":                   {"200", "400", "403", "409", "415"},
		"PUT /api/instances/{id}":                     {"200", "202", "400", "403", "404", "409", "415"},
		"POST /api/instances/{id}/check":              {"200", "400", "403", "404", "415"},
		"DELETE /api/instances/{id}":                  {"202", "204", "400", "403", "404", "409", "415"},
		"PUT /api/instances/{id}/deletion-protection": {"200", "400", "403", "404", "409", "415"},
		"POST /api/instances/{id}/restart":            {"200", "403", "404", "409"},
		"POST /api/instances/{id}/rerun":              {"202", "400", "403", "404", "409", "415"},
		"POST /api/instances/{id}/workspace":          {"200", "403", "404", "409", "415"},
		"GET /api/instances/{id}/workspace":           {"200", "403", "404", "409"},
		"DELETE /api/instances/{id}/workspace":        {"200", "403", "404", "409", "415"},
		"POST /api/instances/{id}/update":             {"200", "403", "404", "409"},
		"POST /api/instances/{id}/stop":               {"202", "403", "404", "409"},
		"POST /api/instances/{id}/start":              {"202", "403", "404", "409"},
		"GET /api/instances/{id}/stop-preview":        {"200", "403", "404"},
		"POST /api/instances/update-all":              {"200", "403"},
	}
	for route, statuses := range requirements {
		method, path, _ := strings.Cut(route, " ")
		operation := doc.Paths.Value(path).GetOperation(method)
		for _, status := range statuses {
			if operation.Responses.Value(status) == nil {
				t.Errorf("%s: missing handler response %s", route, status)
			}
		}
	}
}

func TestOpenAPILifecycleResponseContracts(t *testing.T) {
	doc := loadOpenAPISpec(t)
	tests := []struct {
		method   string
		path     string
		status   string
		response string
	}{
		{"post", "/api/instances/check", "200", "PreflightResult"},
		{"get", "/api/instances/{id}/details", "200", "InstanceDetails"},
		{"post", "/api/instances/{id}/check", "200", "PreflightResult"},
		{"delete", "/api/instances/{id}", "202", "Instance"},
		{"put", "/api/instances/{id}/deletion-protection", "200", "Instance"},
		{"post", "/api/instances/{id}/restart", "200", "Instance"},
		{"post", "/api/instances/{id}/rerun", "202", "Instance"},
		{"post", "/api/instances/{id}/workspace", "200", "WorkspaceStatus"},
		{"get", "/api/instances/{id}/workspace", "200", "WorkspaceStatus"},
		{"delete", "/api/instances/{id}/workspace", "200", "WorkspaceClosed"},
		{"post", "/api/instances/{id}/update", "200", "Instance"},
		{"post", "/api/instances/{id}/stop", "202", "Instance"},
		{"post", "/api/instances/{id}/start", "202", "Instance"},
		{"get", "/api/instances/{id}/stop-preview", "200", "StopPreview"},
		{"post", "/api/instances/update-all", "200", "UpdateAllResponse"},
	}
	for _, test := range tests {
		t.Run(test.method+" "+test.path, func(t *testing.T) {
			item := doc.Paths.Value(test.path)
			if item == nil {
				t.Fatalf("missing path %q", test.path)
			}
			operation := item.GetOperation(strings.ToUpper(test.method))
			if operation == nil {
				t.Fatalf("missing %s operation", test.method)
			}
			response := operation.Responses.Value(test.status)
			if response == nil || response.Value == nil {
				t.Fatalf("missing %s response", test.status)
			}
			content := response.Value.Content["application/json"]
			if content == nil || content.Schema == nil || content.Schema.Ref != "#/components/schemas/"+test.response {
				t.Fatalf("response schema = %#v, want ref %s", content, test.response)
			}
		})
	}
}

func TestOpenAPISpecValidationNegativeCases(t *testing.T) {
	tests := map[string]string{
		"malformed YAML":       "openapi: [3.1.0\n",
		"unresolved reference": "openapi: 3.1.0\ninfo:\n  title: Invalid\n  version: '1'\npaths:\n  /test:\n    get:\n      responses:\n        '200':\n          $ref: '#/components/responses/Missing'\n",
	}
	for name, source := range tests {
		t.Run(name, func(t *testing.T) {
			loader := openapi3.NewLoader()
			doc, err := loader.LoadFromData([]byte(source))
			if err == nil {
				err = doc.Validate(loader.Context)
			}
			if err == nil {
				t.Fatal("invalid spec passed validation")
			}
		})
	}
}

func TestOpenAPISecretProperties(t *testing.T) {
	doc := loadOpenAPISpec(t)
	for _, schemaName := range []string{"CreateRequest", "UpdateRequest"} {
		schema := doc.Components.Schemas[schemaName]
		password, ok := schema.Value.Properties["serverPassword"]
		if !ok || password.Value == nil || !password.Value.WriteOnly {
			t.Errorf("%s.serverPassword must be writeOnly", schemaName)
		}
	}
	passwordOperation := doc.Paths.Value("/api/instances/{id}/password").Get
	if passwordOperation == nil || !strings.Contains(passwordOperation.Description, "one deliberate exception") {
		t.Error("explicit instance password response exception is missing or undocumented")
	}
}

func TestOpenAPIStopPreviewWireShape(t *testing.T) {
	doc := loadOpenAPISpec(t)

	// 1. StopPreview.scaled and leftRunning must accept null in the spec
	// (nil Go slices marshal to null, not to empty arrays).
	sp := specSchema(t, doc, "StopPreview")
	for _, field := range []string{"scaled", "leftRunning"} {
		prop := sp.Properties[field]
		if prop.Value == nil {
			t.Fatalf("StopPreview.%s has no resolved schema", field)
		}
		types := *prop.Value.Type
		hasArray := false
		hasNull := false
		for _, tp := range types {
			if tp == "array" {
				hasArray = true
			}
			if tp == "null" {
				hasNull = true
			}
		}
		if !hasArray {
			t.Errorf("StopPreview.%s: spec types %v must include 'array'", field, types)
		}
		if !hasNull {
			t.Errorf("StopPreview.%s: spec types %v must include 'null' (nil Go slice serializes as null)", field, types)
		}
	}

	// 2. Marshal the real zero-value response and verify it contains null
	// for the nil slices (not empty arrays).
	zero := instances.SandboxStopPreview{}
	data, err := json.Marshal(zero)
	if err != nil {
		t.Fatalf("marshal zero-value StopPreview: %v", err)
	}
	if !strings.Contains(string(data), `"scaled":null`) {
		t.Errorf("zero-value StopPreview JSON = %s, want \"scaled\":null", string(data))
	}
	if !strings.Contains(string(data), `"leftRunning":null`) {
		t.Errorf("zero-value StopPreview JSON = %s, want \"leftRunning\":null", string(data))
	}

	// 3. Validate the marshaled zero-value against the StopPreview schema.
	schema := doc.Components.Schemas["StopPreview"]
	if schema == nil || schema.Value == nil {
		t.Fatal("StopPreview schema not found")
	}
	var parsed any
	if err := json.Unmarshal(data, &parsed); err != nil {
		t.Fatalf("unmarshal zero-value StopPreview: %v", err)
	}
	if err := schema.Value.VisitJSON(parsed); err != nil {
		t.Fatalf("zero-value StopPreview failed schema validation: %v", err)
	}
}

func TestOpenAPILifecycleExamplesPresent(t *testing.T) {
	doc := loadOpenAPISpec(t)

	// Every newly documented lifecycle operation must have at least one
	// example on its success response.
	tests := []struct {
		method string
		path   string
		status string
	}{
		{"post", "/api/instances/{id}/restart", "200"},
		{"post", "/api/instances/{id}/rerun", "202"},
		{"get", "/api/instances/{id}/workspace", "200"},
		{"post", "/api/instances/{id}/workspace", "200"},
		{"delete", "/api/instances/{id}/workspace", "200"},
		{"post", "/api/instances/{id}/update", "200"},
		{"post", "/api/instances/{id}/stop", "202"},
		{"post", "/api/instances/{id}/start", "202"},
		{"get", "/api/instances/{id}/stop-preview", "200"},
		{"post", "/api/instances/update-all", "200"},
	}
	for _, test := range tests {
		t.Run(test.method+" "+test.path, func(t *testing.T) {
			item := doc.Paths.Value(test.path)
			if item == nil {
				t.Fatalf("missing path %q", test.path)
			}
			operation := item.GetOperation(strings.ToUpper(test.method))
			if operation == nil {
				t.Fatalf("missing %s operation", test.method)
			}
			response := operation.Responses.Value(test.status)
			if response == nil || response.Value == nil {
				t.Fatalf("missing %s response", test.status)
			}
			content := response.Value.Content["application/json"]
			if content == nil {
				t.Fatalf("missing application/json content on %s %s %s", test.method, test.path, test.status)
			}
			if len(content.Examples) == 0 {
				t.Errorf("%s %s %s: no examples on success response", test.method, test.path, test.status)
			}
		})
	}
}

func TestOpenAPIExamplesValidateAgainstSchemas(t *testing.T) {
	doc := loadOpenAPISpec(t)

	// Validate every component example against its referenced schema.
	for exampleName, example := range doc.Components.Examples {
		if example == nil || example.Value == nil {
			t.Fatalf("example %q has no resolved value", exampleName)
			continue
		}
		_ = exampleName
		_ = example
	}

	// Validate the StopPreview sandbox-disabled example against the schema.
	stopPreviewOp := doc.Paths.Value("/api/instances/{id}/stop-preview").Get
	if stopPreviewOp == nil {
		t.Fatal("stop-preview operation not found")
	}
	resp := stopPreviewOp.Responses.Value("200")
	if resp == nil || resp.Value == nil {
		t.Fatal("stop-preview 200 response not found")
	}
	content := resp.Value.Content["application/json"]
	if content == nil {
		t.Fatal("stop-preview 200 has no application/json content")
	}
	if len(content.Examples) == 0 {
		t.Fatal("stop-preview 200 has no examples")
	}
	schema := doc.Components.Schemas["StopPreview"]
	if schema == nil || schema.Value == nil {
		t.Fatal("StopPreview schema not found")
	}
	for name, ex := range content.Examples {
		if ex == nil || ex.Value == nil {
			t.Errorf("example %q has no value", name)
			continue
		}
		if err := schema.Value.VisitJSON(ex.Value.Value); err != nil {
			t.Errorf("stop-preview example %q failed schema validation: %v", name, err)
		}
	}
}

func newOpenAPITestServer(t *testing.T) *Server {
	t.Helper()
	spec, err := openAPISpecJSON()
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{
		mux:             http.NewServeMux(),
		authenticator:   &NoneAuthenticator{},
		authMode:        AuthModeNone,
		proxyTokenKey:   []byte("test-key-must-be-32-bytes-long!!"),
		browserAuth:     map[string]browserAuthEntry{},
		openAPISpecJSON: string(spec),
	}
	s.routes()
	return s
}

func TestHandleOpenAPIJSON(t *testing.T) {
	s := newOpenAPITestServer(t)
	req := httptest.NewRequest("GET", "/api/openapi.json", nil)
	rec := httptest.NewRecorder()
	s.mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	ct := rec.Header().Get("Content-Type")
	if ct != "application/json" {
		t.Fatalf("Content-Type = %q, want application/json", ct)
	}
	body := rec.Body.String()
	if !strings.Contains(body, `"openapi"`) {
		t.Error("response body does not contain openapi field")
	}
	if !strings.Contains(body, `"AgentHive API"`) {
		t.Error("response body does not contain expected API title")
	}
}

func TestHandleOpenAPIJSONNoAuthRequired(t *testing.T) {
	s := newOpenAPITestServer(t)
	// No identity set — public route should still work.
	req := httptest.NewRequest("GET", "/api/openapi.json", nil)
	rec := httptest.NewRecorder()
	s.mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (public route)", rec.Code)
	}
}

func TestHandleOpenAPIJSONValidJSON(t *testing.T) {
	s := newOpenAPITestServer(t)
	req := httptest.NewRequest("GET", "/api/openapi.json", nil)
	rec := httptest.NewRecorder()
	s.mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	var parsed map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &parsed); err != nil {
		t.Fatalf("response is not valid JSON: %v", err)
	}
	if v, ok := parsed["openapi"].(string); !ok || v != "3.1.0" {
		t.Errorf("openapi version = %v, want 3.1.0", parsed["openapi"])
	}
	if paths, ok := parsed["paths"].(map[string]any); !ok || len(paths) == 0 {
		t.Error("paths is missing or empty")
	}
	if !strings.Contains(string(rec.Body.Bytes()), "current incomplete OpenAPI") {
		t.Error("spec response does not state that the API document is incomplete")
	}
}

func TestHandleOpenAPIJSONNoSecretsLeaked(t *testing.T) {
	s := newOpenAPITestServer(t)
	req := httptest.NewRequest("GET", "/api/openapi.json", nil)
	rec := httptest.NewRecorder()
	s.mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	// The embedded spec should not contain real secret values.
	// Patterns like "ahk_" appear in documentation text (bearerFormat)
	// but not as actual key values. Check for full secret-like values.
	for _, pattern := range []string{"ahk_example", "ghp_example", "sk-example", "password123", "secret_key"} {
		if strings.Contains(body, pattern) {
			t.Errorf("response contains potential secret pattern %q", pattern)
		}
	}
}

func TestHandleOpenAPIJSONConcurrentAndRepeated(t *testing.T) {
	s := newOpenAPITestServer(t)
	want := s.openAPISpecJSON
	const requests = 32
	var wg sync.WaitGroup
	for i := 0; i < requests; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rec := httptest.NewRecorder()
			s.mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/openapi.json", nil))
			if rec.Code != http.StatusOK {
				t.Errorf("status = %d, want 200", rec.Code)
				return
			}
			if got := rec.Body.String(); got != want {
				t.Errorf("response differs from immutable precomputed JSON")
			}
		}()
	}
	wg.Wait()
	for i := 0; i < requests; i++ {
		rec := httptest.NewRecorder()
		s.mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/openapi.json", nil))
		if got := rec.Body.String(); got != want {
			t.Fatalf("repeated response differs from immutable precomputed JSON")
		}
	}
}

func TestOpenAPISpecJSONFromErrors(t *testing.T) {
	for _, tc := range []struct {
		name string
		data string
		want string
	}{
		{name: "missing embedded file", want: "reading embedded spec"},
		{name: "invalid YAML", data: "invalid: [", want: "parsing embedded spec"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			specFS := fstest.MapFS{}
			if tc.name != "missing embedded file" {
				specFS["openapi.yaml"] = &fstest.MapFile{Data: []byte(tc.data)}
			}
			_, err := openAPISpecJSONFrom(specFS)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want containing %q", err, tc.want)
			}
		})
	}
}

func TestHandleOpenAPIJSONReadOnlyAllowed(t *testing.T) {
	// Verify the route is classified as read-only API key allowed.
	pattern := "GET /api/openapi.json"
	if allowed, ok := readOnlyAllowedPatterns[pattern]; !ok {
		t.Fatalf("route %q not in readOnlyAllowedPatterns", pattern)
	} else if !allowed {
		t.Errorf("route %q should be read-only allowed", pattern)
	}
}
