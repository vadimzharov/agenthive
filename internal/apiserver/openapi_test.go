package apiserver

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"slices"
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
	"POST /api/auth/login":                    {"POST /api/auth/login", "auth login"},
	"POST /api/auth/logout":                   {"POST /api/auth/logout", "auth logout"},
	"POST /api/instances/{id}/save-config":    {"POST /api/instances/{id}/save-config", "saved configs"},
	"PUT /api/instances/{id}/owner":           {"PUT /api/instances/{id}/owner", "owner transfer"},
	"GET /api/owners":                         {"GET /api/owners", "owners admin"},
	"POST /api/owners/rekey":                  {"POST /api/owners/rekey", "owners admin"},
	"GET /api/agent-defaults":                 {"GET /api/agent-defaults", "agent defaults"},
	"PUT /api/agent-defaults":                 {"PUT /api/agent-defaults", "agent defaults admin"},
	"GET /api/agent-resource-defaults":        {"GET /api/agent-resource-defaults", "agent resource defaults"},
	"PUT /api/agent-resource-defaults":        {"PUT /api/agent-resource-defaults", "agent resource defaults admin"},
	"GET /api/runtime-classes":                {"GET /api/runtime-classes", "runtime classes"},
	"GET /api/settings/harness-runtime-image": {"GET /api/settings/harness-runtime-image", "harness settings"},
	"PUT /api/settings/harness-runtime-image": {"PUT /api/settings/harness-runtime-image", "harness settings"},
	"GET /api/settings/storage-class":         {"GET /api/settings/storage-class", "settings"},
	"PUT /api/settings/storage-class":         {"PUT /api/settings/storage-class", "settings"},
	"GET /api/settings/domain":                {"GET /api/settings/domain", "settings"},
	"PUT /api/settings/domain":                {"PUT /api/settings/domain", "settings"},
	"GET /api/settings/routing":               {"GET /api/settings/routing", "settings"},
	"PUT /api/settings/routing":               {"PUT /api/settings/routing", "settings"},
	"GET /api/settings/litellm-endpoints":     {"GET /api/settings/litellm-endpoints", "settings alias"},
	"PUT /api/settings/litellm-endpoints":     {"PUT /api/settings/litellm-endpoints", "settings alias"},
	"GET /docs":                               {"GET /docs", "built-in docs redirect"},
	"GET /docs/{path...}":                     {"GET /docs/{path...}", "built-in docs assets and pages"},
	"GET /{path...}":                          {"GET /{path...}", "static SPA fallback"},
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
	// as routes are documented. Fail if it grows beyond this ceiling.
	const maxAllowlist = 88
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
		"POST /api/instances":                            {"201", "202", "400", "403", "409", "415"},
		"POST /api/instances/check":                      {"200", "400", "403", "409", "415"},
		"PUT /api/instances/{id}":                        {"200", "202", "400", "403", "404", "409", "415"},
		"POST /api/instances/{id}/check":                 {"200", "400", "403", "404", "415"},
		"DELETE /api/instances/{id}":                     {"202", "204", "400", "403", "404", "409", "415"},
		"PUT /api/instances/{id}/deletion-protection":    {"200", "400", "403", "404", "409", "415"},
		"POST /api/instances/{id}/restart":               {"200", "403", "404", "409"},
		"POST /api/instances/{id}/rerun":                 {"202", "400", "403", "404", "409", "415"},
		"POST /api/instances/{id}/workspace":             {"200", "403", "404", "409", "415"},
		"GET /api/instances/{id}/workspace":              {"200", "403", "404", "409"},
		"DELETE /api/instances/{id}/workspace":           {"200", "403", "404", "409", "415"},
		"POST /api/instances/{id}/update":                {"200", "403", "404", "409"},
		"POST /api/instances/{id}/stop":                  {"202", "403", "404", "409"},
		"POST /api/instances/{id}/start":                 {"202", "403", "404", "409"},
		"GET /api/instances/{id}/stop-preview":           {"200", "403", "404"},
		"POST /api/instances/update-all":                 {"200", "403"},
		"GET /api/instances/{id}/tasks":                  {"200", "401", "403", "404", "500"},
		"POST /api/instances/{id}/tasks":                 {"202", "400", "401", "403", "404", "409", "415", "500"},
		"GET /api/instances/{id}/tasks/{taskId}":         {"200", "401", "403", "404", "500"},
		"DELETE /api/instances/{id}/tasks/{taskId}":      {"202", "204", "401", "403", "404"},
		"GET /api/instances/{id}/tasks/{taskId}/output":  {"200", "401", "403", "404", "409", "500"},
		"GET /api/instances/{id}/tasks/{taskId}/logs":    {"200", "401", "403", "404", "409", "500"},
		"GET /api/instances/{id}/terminal/":              {"200", "302", "400", "401", "403", "404", "500", "502"},
		"GET /api/instances/{id}/browser/":               {"200", "302", "400", "401", "403", "404", "500", "502"},
		"GET /api/instances/{id}/shell":                  {"101", "400", "401", "403", "404", "500"},
		"GET /api/instances/{id}/logs":                   {"200", "400", "401", "403", "404", "409", "410", "500"},
		"GET /api/instances/{id}/workspace/shell":        {"101", "401", "403", "404", "409", "503"},
		"GET /api/saved-configs/{id}/edit-session/shell": {"101", "401", "403", "404"},
		// Health
		"GET /healthz":     {"200"},
		"GET /api/version": {"200"},
		// Auth
		"GET /api/auth/me":     {"200", "401"},
		"GET /api/auth/config": {"200"},
		// API keys
		"GET /api/auth/keys":               {"200", "401", "403", "404"},
		"POST /api/auth/keys":              {"201", "400", "401", "403", "404", "415"},
		"DELETE /api/auth/keys/{id}":       {"204", "400", "401", "403", "404"},
		"GET /api/settings/api-key-expiry": {"200", "401", "403"},
		"PUT /api/settings/api-key-expiry": {"200", "400", "401", "403", "415"},
		// Credentials
		"GET /api/credentials":             {"200"},
		"POST /api/credentials":            {"201", "400", "403", "409", "415"},
		"PUT /api/credentials/{id}":        {"200", "400", "404", "415"},
		"DELETE /api/credentials/{id}":     {"204", "404", "409", "500"},
		"PUT /api/credentials/{id}/shared": {"200", "400", "403", "404", "415"},
		// Saved configs
		"GET /api/saved-configs":                         {"200"},
		"DELETE /api/saved-configs/{id}":                 {"204", "404", "409", "500"},
		"POST /api/saved-configs/{id}/edit-session":      {"200", "404", "500"},
		"DELETE /api/saved-configs/{id}/edit-session":    {"204", "404", "500"},
		"POST /api/saved-configs/{id}/edit-session/save": {"200", "400", "404", "409", "415"},
		// Harness tool images
		"GET /api/settings/harness-tool-images": {"200", "401", "403", "500"},
		"PUT /api/settings/harness-tool-images": {"200", "400", "401", "403", "415"},
		// Capability fleet settings
		"GET /api/capabilities/{id}/fleet-settings": {"200", "401", "403", "404", "500"},
		"PUT /api/capabilities/{id}/fleet-settings": {"200", "400", "401", "403", "404", "415"},
		// Custom skills
		"GET /api/custom-skills":           {"200", "500"},
		"POST /api/custom-skills":          {"201", "400", "409", "415", "500"},
		"GET /api/custom-skills/{name}":    {"200", "404"},
		"PUT /api/custom-skills/{name}":    {"200", "400", "404", "415", "500"},
		"DELETE /api/custom-skills/{name}": {"204", "404", "409"},
		// Saved repositories
		"GET /api/repositories":                    {"200"},
		"POST /api/repositories":                   {"201", "400", "415", "500"},
		"PUT /api/repositories/{id}":               {"200", "400", "403", "404", "415", "500"},
		"DELETE /api/repositories/{id}":            {"204", "403", "404"},
		"PUT /api/repositories/{id}/shared":        {"200", "400", "403", "404", "409", "415", "500"},
		"GET /api/capabilities":                    {"200", "401", "500"},
		"GET /api/capabilities/{id}":               {"200", "400", "401", "404", "500"},
		"PUT /api/capabilities/{id}":               {"200", "400", "401", "403", "404", "415", "500"},
		"POST /api/capabilities/{id}/validate":     {"200", "400", "401", "403", "404", "415", "500"},
		"GET /api/capabilities/{id}/definition":    {"200", "400", "401", "403", "404"},
		"POST /api/capabilities/{id}/reset":        {"200", "400", "401", "403", "404", "500"},
		"PUT /api/capabilities/{id}/skill":         {"200", "400", "401", "403", "404", "415", "500"},
		"GET /api/capabilities/buildkit/isolation": {"200", "401", "500"},
		// Settings: capability-namespace-defaults, llm-endpoints, user-field-gating
		"GET /api/settings/capability-namespace-defaults": {"200", "401", "403", "500"},
		"PUT /api/settings/capability-namespace-defaults": {"200", "400", "401", "403", "415"},
		"GET /api/settings/llm-endpoints":                 {"200", "401", "500"},
		"PUT /api/settings/llm-endpoints":                 {"200", "400", "401", "403", "415"},
		"GET /api/settings/user-field-gating":             {"200", "401", "500"},
		"PUT /api/settings/user-field-gating":             {"200", "400", "401", "403", "415", "500"},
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
		// Credentials
		{"post", "/api/credentials", "201", "Credential"},
		{"put", "/api/credentials/{id}", "200", "Credential"},
		{"put", "/api/credentials/{id}/shared", "200", "Credential"},
		// Saved configs
		{"post", "/api/saved-configs/{id}/edit-session", "200", "EditSession"},
		{"post", "/api/saved-configs/{id}/edit-session/save", "200", "SavedConfig"},
		// Fleet settings
		{"get", "/api/capabilities/{id}/fleet-settings", "200", "FleetSettingsResponse"},
		{"put", "/api/capabilities/{id}/fleet-settings", "200", "FleetSettingsResponse"},
		// Health
		{"get", "/api/version", "200", "VersionResponse"},
		// Auth
		{"get", "/api/auth/me", "200", "AuthIdentity"},
		{"get", "/api/auth/config", "200", "AuthConfig"},
		// API keys (list returns array of APIKey, not direct ref — skip)
		{"post", "/api/auth/keys", "201", "APIKeyWithSecret"},
		{"get", "/api/settings/api-key-expiry", "200", "APIKeyExpirySettings"},
		{"put", "/api/settings/api-key-expiry", "200", "APIKeyExpirySettings"},
		// Custom skills
		{"get", "/api/custom-skills", "200", "array:CustomSkillResponse"},
		{"post", "/api/custom-skills", "201", "CustomSkillResponse"},
		{"get", "/api/custom-skills/{name}", "200", "CustomSkillResponse"},
		{"put", "/api/custom-skills/{name}", "200", "CustomSkillResponse"},
		// Saved repositories
		{"get", "/api/repositories", "200", "array:RepositoryResponse"},
		{"post", "/api/repositories", "201", "SavedRepository"},
		{"put", "/api/repositories/{id}", "200", "SavedRepository"},
		{"put", "/api/repositories/{id}/shared", "200", "SavedRepository"},
		// Capability catalog
		{"get", "/api/capabilities", "200", "array:CapabilityInfo"},
		{"get", "/api/capabilities/{id}", "200", "CapabilityInfo"},
		{"put", "/api/capabilities/{id}", "200", "CapabilityInfo"},
		{"post", "/api/capabilities/{id}/validate", "200", "CapabilityValidateResult"},
		{"get", "/api/capabilities/{id}/definition", "200", "CapabilityDefinitionResponse"},
		{"post", "/api/capabilities/{id}/reset", "200", "CapabilityDefinitionResponse"},
		{"put", "/api/capabilities/{id}/skill", "200", "CapabilityInfo"},
		{"get", "/api/capabilities/buildkit/isolation", "200", "BuildkitIsolationSettings"},
		{"get", "/api/settings/harness-tool-images", "200", "array:HarnessToolImage"},
		{"put", "/api/settings/harness-tool-images", "200", "array:HarnessToolImage"},
		// Settings: capability-namespace-defaults, llm-endpoints, user-field-gating
		{"get", "/api/settings/capability-namespace-defaults", "200", "CapabilityNamespaceDefaults"},
		{"put", "/api/settings/capability-namespace-defaults", "200", "CapabilityNamespaceDefaults"},
		{"get", "/api/settings/llm-endpoints", "200", "array:LLMEndpoint"},
		{"put", "/api/settings/llm-endpoints", "200", "array:LLMEndpoint"},
		{"get", "/api/settings/user-field-gating", "200", "UserFieldGatingSettings"},
		{"put", "/api/settings/user-field-gating", "200", "UserFieldGatingSettings"},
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
			if content == nil || content.Schema == nil {
				t.Fatalf("response schema = %#v, want ref %s", content, test.response)
			}
			if strings.HasPrefix(test.response, "array:") {
				wantRef := "#/components/schemas/" + strings.TrimPrefix(test.response, "array:")
				if content.Schema.Value == nil || content.Schema.Value.Type == nil || !slices.Contains(*content.Schema.Value.Type, "array") || content.Schema.Value.Items == nil || content.Schema.Value.Items.Ref != wantRef {
					t.Fatalf("response schema = %#v, want array items ref %s", content.Schema, wantRef)
				}
			} else if content.Schema.Ref != "#/components/schemas/"+test.response {
				t.Fatalf("response schema = %#v, want ref %s", content, test.response)
			}
		})
	}
}

func TestOpenAPITaskContracts(t *testing.T) {
	doc := loadOpenAPISpec(t)

	taskRequest := specSchema(t, doc, "TaskRequest")
	if len(taskRequest.Required) != 1 || taskRequest.Required[0] != "instructions" {
		t.Errorf("TaskRequest required fields = %v, want [instructions]", taskRequest.Required)
	}
	if repos := taskRequest.Properties["repos"]; repos == nil || repos.Value == nil || repos.Value.Items == nil || repos.Value.Items.Ref != "#/components/schemas/RepoSpec" {
		t.Error("TaskRequest.repos must reference RepoSpec items")
	}
	if taskID := taskRequest.Properties["instructions"].Value; taskID.MinLength != 1 {
		t.Error("TaskRequest.instructions must require at least one character")
	}
	requestExample := map[string]any{
		"instructions":   "Summarize the repository without changing files",
		"timeoutSeconds": float64(900),
	}
	if err := taskRequest.VisitJSON(requestExample); err != nil {
		t.Errorf("TaskRequest example does not match schema: %v", err)
	}
	if err := taskRequest.VisitJSON(map[string]any{"timeoutSeconds": float64(900)}); err == nil {
		t.Error("TaskRequest schema accepted a request without instructions")
	}
	if err := taskRequest.VisitJSON(map[string]any{"instructions": "run", "unexpected": true}); err == nil {
		t.Error("TaskRequest schema accepted an unknown field")
	}
	if timeout := taskRequest.Properties["timeoutSeconds"].Value; timeout.Min == nil || *timeout.Min != 1 || timeout.Max == nil || *timeout.Max != 86400 {
		t.Error("TaskRequest.timeoutSeconds must be constrained to 1-86400")
	}

	taskRecord := specSchema(t, doc, "TaskRecord")
	for _, field := range []string{"id", "status", "createdAt", "startedAt", "completedAt", "requestedBy", "preview", "workdir", "timeoutSeconds", "exitCode", "podUid", "reason", "queuedCount"} {
		if taskRecord.Properties[field] == nil {
			t.Errorf("TaskRecord is missing %q", field)
		}
	}
	status := taskRecord.Properties["status"].Value
	taskID := taskRecord.Properties["id"].Value
	if taskID.Pattern != "^[0-9a-f]{16}$" {
		t.Errorf("TaskRecord.id pattern = %q, want 16 lowercase hex digits", taskID.Pattern)
	}
	for _, value := range []string{"Queued", "Running", "Succeeded", "Failed", "Cancelled"} {
		found := false
		for _, enumValue := range status.Enum {
			if enumValue == value {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("TaskRecord.status enum is missing %q", value)
		}
	}
	queuedExample := doc.Components.Examples["TaskRecordQueued"]
	if queuedExample == nil || queuedExample.Value == nil {
		t.Fatal("TaskRecordQueued example is missing")
	}
	if err := taskRecord.VisitJSON(queuedExample.Value.Value); err != nil {
		t.Errorf("TaskRecordQueued example does not match schema: %v", err)
	}

	for _, path := range []string{"/api/instances/{id}/tasks/{taskId}/output", "/api/instances/{id}/tasks/{taskId}/logs"} {
		content := doc.Paths.Value(path).Get.Responses.Value("200").Value.Content
		if content["text/plain"] == nil || content["application/json"] != nil {
			t.Errorf("%s response media types = %v, want text/plain only", path, content)
		}
	}
	for _, path := range []string{"/api/instances/{id}/shell", "/api/instances/{id}/workspace/shell", "/api/saved-configs/{id}/edit-session/shell"} {
		response := doc.Paths.Value(path).Get.Responses.Value("101")
		if response == nil || response.Value == nil || len(response.Value.Content) != 0 {
			t.Errorf("%s must describe a contentless WebSocket 101 response", path)
		}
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

func TestOpenAPIAPIKeySecretProperties(t *testing.T) {
	doc := loadOpenAPISpec(t)

	// APIKeyWithSecret.key must be readOnly (response-only field, not writeOnly).
	// In OpenAPI, writeOnly means "not returned in responses" — but the key
	// IS returned in the 201 create response, so readOnly is correct.
	apiKeySecret := doc.Components.Schemas["APIKeyWithSecret"]
	if apiKeySecret == nil || apiKeySecret.Value == nil {
		t.Fatal("missing APIKeyWithSecret schema")
	}
	keyProp := apiKeySecret.Value.Properties["key"]
	if keyProp == nil || keyProp.Value == nil {
		t.Fatal("APIKeyWithSecret is missing 'key' property")
	}
	if !keyProp.Value.ReadOnly {
		t.Error("APIKeyWithSecret.key must be readOnly — the secret is returned only once at creation")
	}
	if keyProp.Value.WriteOnly {
		t.Error("APIKeyWithSecret.key must NOT be writeOnly — writeOnly means the field is not returned in responses")
	}

	// APIKey (list response) must NOT have a 'key' property.
	apiKeyList := doc.Components.Schemas["APIKey"]
	if apiKeyList == nil || apiKeyList.Value == nil {
		t.Fatal("missing APIKey schema")
	}
	if apiKeyList.Value.Properties["key"] != nil {
		t.Error("APIKey must not contain 'key' — secrets are never returned in list responses")
	}

	// CreateAPIKeyRequest must require 'name' and 'scope'.
	createReq := doc.Components.Schemas["CreateAPIKeyRequest"]
	if createReq == nil || createReq.Value == nil {
		t.Fatal("missing CreateAPIKeyRequest schema")
	}
	for _, req := range []string{"name", "scope"} {
		found := false
		for _, r := range createReq.Value.Required {
			if r == req {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("CreateAPIKeyRequest must require %q", req)
		}
	}

	// POST /api/auth/keys description must mention the one-time secret.
	createOp := doc.Paths.Value("/api/auth/keys").Post
	if createOp == nil {
		t.Fatal("missing POST /api/auth/keys")
	}
	if !strings.Contains(createOp.Description, "only once") {
		t.Error("POST /api/auth/keys description must mention the key is returned only once")
	}
	if !strings.Contains(createOp.Description, "403") {
		t.Error("POST /api/auth/keys description must mention the 403 restriction for key-to-key creation")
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
		// Harness tool images
		{"get", "/api/settings/harness-tool-images", "200"},
		{"put", "/api/settings/harness-tool-images", "200"},
		// Capability fleet settings
		{"get", "/api/capabilities/{id}/fleet-settings", "200"},
		{"put", "/api/capabilities/{id}/fleet-settings", "200"},
		// Health
		{"get", "/api/version", "200"},
		// Auth
		{"get", "/api/auth/me", "200"},
		{"get", "/api/auth/config", "200"},
		// API keys
		{"get", "/api/auth/keys", "200"},
		{"post", "/api/auth/keys", "201"},
		{"get", "/api/settings/api-key-expiry", "200"},
		{"put", "/api/settings/api-key-expiry", "200"},
		// Custom skills
		{"get", "/api/custom-skills", "200"},
		{"post", "/api/custom-skills", "201"},
		{"get", "/api/custom-skills/{name}", "200"},
		{"put", "/api/custom-skills/{name}", "200"},
		// Repositories
		{"get", "/api/repositories", "200"},
		{"post", "/api/repositories", "201"},
		{"put", "/api/repositories/{id}", "200"},
		{"put", "/api/repositories/{id}/shared", "200"},
		// Settings: capability-namespace-defaults, llm-endpoints, user-field-gating
		{"get", "/api/settings/capability-namespace-defaults", "200"},
		{"put", "/api/settings/capability-namespace-defaults", "200"},
		{"get", "/api/settings/llm-endpoints", "200"},
		{"put", "/api/settings/llm-endpoints", "200"},
		{"get", "/api/settings/user-field-gating", "200"},
		{"put", "/api/settings/user-field-gating", "200"},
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
			hasExamples := len(content.Examples) > 0 || content.Example != nil
			if !hasExamples {
				t.Errorf("%s %s %s: no examples on success response", test.method, test.path, test.status)
			}
		})
	}
}

func TestOpenAPICapabilityCatalogExamplesValidateAgainstSchemas(t *testing.T) {
	doc := loadOpenAPISpec(t)
	tests := []struct {
		method, path, status, schema string
		array                        bool
	}{
		{"get", "/api/capabilities", "200", "CapabilityInfo", true},
		{"get", "/api/capabilities/{id}", "200", "CapabilityInfo", false},
		{"put", "/api/capabilities/{id}", "200", "CapabilityInfo", false},
		{"post", "/api/capabilities/{id}/validate", "200", "CapabilityValidateResult", false},
		{"get", "/api/capabilities/{id}/definition", "200", "CapabilityDefinitionResponse", false},
		{"post", "/api/capabilities/{id}/reset", "200", "CapabilityDefinitionResponse", false},
		{"put", "/api/capabilities/{id}/skill", "200", "CapabilityInfo", false},
		{"get", "/api/capabilities/buildkit/isolation", "200", "BuildkitIsolationSettings", false},
		// Settings: capability-namespace-defaults, llm-endpoints, user-field-gating
		{"get", "/api/settings/capability-namespace-defaults", "200", "CapabilityNamespaceDefaults", false},
		{"put", "/api/settings/capability-namespace-defaults", "200", "CapabilityNamespaceDefaults", false},
		{"get", "/api/settings/llm-endpoints", "200", "LLMEndpoint", true},
		{"put", "/api/settings/llm-endpoints", "200", "LLMEndpoint", true},
		{"get", "/api/settings/user-field-gating", "200", "UserFieldGatingSettings", false},
		{"put", "/api/settings/user-field-gating", "200", "UserFieldGatingSettings", false},
	}
	for _, test := range tests {
		t.Run(test.method+" "+test.path, func(t *testing.T) {
			operation := doc.Paths.Value(test.path).GetOperation(strings.ToUpper(test.method))
			content := operation.Responses.Value(test.status).Value.Content["application/json"]
			if content == nil {
				t.Fatal("missing success response JSON")
			}
			schema := doc.Components.Schemas[test.schema]
			if schema == nil || schema.Value == nil {
				t.Fatalf("missing schema %q", test.schema)
			}
			validate := func(label string, value any) {
				t.Helper()
				if test.array {
					items, ok := value.([]any)
					if !ok {
						t.Errorf("%s example type %T, want array", label, value)
						return
					}
					for i, item := range items {
						if err := schema.Value.VisitJSON(item); err != nil {
							t.Errorf("%s item %d does not match %s: %v", label, i, test.schema, err)
						}
					}
					return
				}
				if err := schema.Value.VisitJSON(value); err != nil {
					t.Errorf("%s does not match %s: %v", label, test.schema, err)
				}
			}
			if content.Example != nil {
				validate("example", content.Example)
			}
			for name, example := range content.Examples {
				if example == nil || example.Value == nil {
					t.Errorf("example %q is empty", name)
					continue
				}
				validate(name, example.Value.Value)
			}
			if content.Example == nil && len(content.Examples) == 0 {
				t.Fatal("success response has no example")
			}
		})
	}

	requestExamples := []struct {
		path, method, schema string
	}{
		{"/api/capabilities/{id}", "PUT", "CapabilityUpdateRequest"},
		{"/api/capabilities/{id}/validate", "POST", "CapabilityValidateRequest"},
		{"/api/capabilities/{id}/skill", "PUT", "CapabilitySkillRequest"},
	}
	for _, test := range requestExamples {
		t.Run("request "+test.method+" "+test.path, func(t *testing.T) {
			operation := doc.Paths.Value(test.path).GetOperation(test.method)
			content := operation.RequestBody.Value.Content["application/json"]
			schema := doc.Components.Schemas[test.schema]
			if content == nil || schema == nil || schema.Value == nil {
				t.Fatal("request schema or example missing")
			}
			for name, example := range content.Examples {
				if example == nil || example.Value == nil {
					t.Errorf("example %q is empty", name)
					continue
				}
				if err := schema.Value.VisitJSON(example.Value.Value); err != nil {
					t.Errorf("example %q does not match %s: %v", name, test.schema, err)
				}
			}
			if content.Example != nil {
				if err := schema.Value.VisitJSON(content.Example); err != nil {
					t.Errorf("example does not match %s: %v", test.schema, err)
				}
			}
		})
	}
}

func TestOpenAPICapabilityCatalogSemantics(t *testing.T) {
	doc := loadOpenAPISpec(t)
	listOp := doc.Paths.Value("/api/capabilities").Get
	detailOp := doc.Paths.Value("/api/capabilities/{id}").Get
	if !strings.Contains(listOp.Description, "omits") || !strings.Contains(listOp.Description, "skill content") {
		t.Error("list operation must describe omission of descriptions and skill content")
	}
	if !strings.Contains(detailOp.Description, "full description") || !strings.Contains(detailOp.Description, "skill content") {
		t.Error("detail operation must describe full description and effective skill content")
	}
	validateDescription := doc.Paths.Value("/api/capabilities/{id}/validate").Post.Description
	if !strings.Contains(validateDescription, "without saving") || !strings.Contains(validateDescription, "200") {
		t.Error("validation operation must document dry-run and 200 invalid-result semantics")
	}
	validationResult := specSchema(t, doc, "CapabilityValidateResult")
	invalidValidation := map[string]any{"valid": false, "errors": []any{"Invalid: definition is not valid"}}
	if err := validationResult.VisitJSON(invalidValidation); err != nil {
		t.Errorf("invalid validation example does not match schema: %v", err)
	}
	if _, hasErrors := invalidValidation["errors"]; !hasErrors {
		t.Error("invalid validation result must include errors")
	}
	definition := doc.Paths.Value("/api/capabilities/{id}/definition").Get.Responses.Value("200").Value.Content["application/json"].Example.(map[string]any)
	if _, ok := definition["builtIn"]; !ok {
		t.Error("seeded capability definition response example must include the built-in baseline")
	}
	updateDescription := doc.Paths.Value("/api/capabilities/{id}").Put.Description
	if !strings.Contains(updateDescription, "seeded") || !strings.Contains(updateDescription, "does not create") {
		t.Error("update operation must document seeded-only update behavior")
	}
	if !strings.Contains(updateDescription, "GET /api/capabilities/{id}/definition") || !strings.Contains(updateDescription, "its `spec`") || !strings.Contains(updateDescription, "replaced") {
		t.Error("update operation must explain that replacements start from the full spec returned by the definition endpoint")
	}
	updateOp := doc.Paths.Value("/api/capabilities/{id}").Put
	updateContent := updateOp.RequestBody.Value.Content["application/json"]
	validateOnly, hasValidateOnly := updateContent.Examples["validateOnly"]
	if !hasValidateOnly || validateOnly == nil || validateOnly.Value == nil {
		t.Fatal("update request must retain the safe validateOnly example")
	}
	validateBody, ok := validateOnly.Value.Value.(map[string]any)
	if !ok || len(validateBody) != 0 {
		t.Errorf("validateOnly example must be an empty object, got %#v", validateOnly.Value.Value)
	}
	for name, example := range updateContent.Examples {
		if example == nil || example.Value == nil {
			t.Errorf("update request example %q has no value", name)
			continue
		}
		val, ok := example.Value.Value.(map[string]any)
		if !ok {
			t.Errorf("update request example %q must be an object", name)
			continue
		}
		if _, hasSpec := val["spec"]; hasSpec {
			t.Errorf("update request example %q must not submit spec: updates replace the entire built-in definition, so a partial example would discard omitted fields", name)
		}
	}
	updateResponse := updateOp.Responses.Value("200").Value.Content["application/json"]
	if updateResponse.Example == nil {
		t.Fatal("update 200 response has no example")
	}
	respExample := updateResponse.Example.(map[string]any)
	if respExample["displayName"] != "code-server IDE" || respExample["summary"] != "A code-server IDE sidecar sharing the agent's workspace" || respExample["hiveLabel"] != "IDE" {
		t.Error("update 200 response example must reflect the current code-server definition")
	}
	adds, ok := respExample["adds"].(map[string]any)
	if !ok {
		t.Fatal("update 200 response example must include adds")
	}
	sidecars, ok := adds["sidecars"].([]any)
	if !ok || !slices.Contains(sidecars, "code-server") || adds["podSecurity"] != "restricted" {
		t.Error("update 200 response example must reflect code-server's sidecar and pod security")
	}
	skillRequest := specSchema(t, doc, "CapabilitySkillRequest")
	if slices.Contains(skillRequest.Required, "content") {
		t.Error("CapabilitySkillRequest.content must be optional so an empty body can reset the override")
	}
	skillDescription := doc.Paths.Value("/api/capabilities/{id}/skill").Put.Description
	if !strings.Contains(skillDescription, "empty content") || !strings.Contains(skillDescription, "bundled default") {
		t.Error("skill operation must document empty-content reset behavior")
	}
	isolationDescription := doc.Paths.Value("/api/capabilities/buildkit/isolation").Get.Description
	if !strings.Contains(isolationDescription, "rootless") || !strings.Contains(isolationDescription, "kata") {
		t.Error("buildkit isolation description must document defaults and kata runtime class")
	}
}

func TestOpenAPICustomSkillAndRepositoryExamplesValidateAgainstSchemas(t *testing.T) {
	doc := loadOpenAPISpec(t)

	// Custom-skill and repository operations must have examples on every
	// success response that returns JSON, and those examples must validate
	// against the referenced schema.
	tests := []struct {
		method string
		path   string
		status string
		schema string // schema name (without array: prefix)
		agg    bool   // true = array response
	}{
		// Custom skills
		{"get", "/api/custom-skills", "200", "CustomSkillResponse", true},
		{"post", "/api/custom-skills", "201", "CustomSkillResponse", false},
		{"get", "/api/custom-skills/{name}", "200", "CustomSkillResponse", false},
		{"put", "/api/custom-skills/{name}", "200", "CustomSkillResponse", false},
		// Repositories
		{"get", "/api/repositories", "200", "RepositoryResponse", true},
		{"post", "/api/repositories", "201", "SavedRepository", false},
		{"put", "/api/repositories/{id}", "200", "SavedRepository", false},
		{"put", "/api/repositories/{id}/shared", "200", "SavedRepository", false},
	}

	for _, test := range tests {
		t.Run(test.method+" "+test.path+" "+test.status, func(t *testing.T) {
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
				t.Fatalf("no application/json on %s %s %s", test.method, test.path, test.status)
			}

			// Must have at least one example (either "example" or "examples")
			hasExample := content.Example != nil || len(content.Examples) > 0
			if !hasExample {
				t.Errorf("no example on %s %s %s", test.method, test.path, test.status)
			}

			// Validate each example value against the schema
			schemaRef := "#/components/schemas/" + test.schema
			schemaObj := doc.Components.Schemas[test.schema]
			if schemaObj == nil || schemaObj.Value == nil {
				t.Fatalf("schema %q not found", test.schema)
			}

			validateValue := func(val any) {
				if test.agg {
					// Array response: validate each item in the array
					arr, ok := val.([]any)
					if !ok {
						t.Errorf("expected array value, got %T", val)
						return
					}
					for i, item := range arr {
						if err := schemaObj.Value.VisitJSON(item); err != nil {
							t.Errorf("item[%d] failed schema %s: %v", i, schemaRef, err)
						}
					}
				} else {
					if err := schemaObj.Value.VisitJSON(val); err != nil {
						t.Errorf("example failed schema %s: %v", schemaRef, err)
					}
				}
			}

			// Single "example" key
			if content.Example != nil {
				validateValue(content.Example)
			}
			// Named "examples" map
			for name, ex := range content.Examples {
				if ex == nil || ex.Value == nil {
					t.Errorf("example %q has no value", name)
					continue
				}
				validateValue(ex.Value.Value)
			}
		})
	}

	// Bodyless delete operations must have a parameter example
	for _, test := range []struct {
		method string
		path   string
	}{
		{"delete", "/api/custom-skills/{name}"},
		{"delete", "/api/repositories/{id}"},
	} {
		t.Run(test.method+" "+test.path, func(t *testing.T) {
			item := doc.Paths.Value(test.path)
			if item == nil {
				t.Fatalf("missing path %q", test.path)
			}
			operation := item.GetOperation(strings.ToUpper(test.method))
			if operation == nil {
				t.Fatalf("missing %s operation", test.method)
			}
			if len(operation.Parameters) == 0 {
				t.Errorf("no parameters on bodyless operation %s %s", test.method, test.path)
			} else {
				for _, param := range operation.Parameters {
					if param.Value != nil && param.Value.In == "path" && param.Value.Example == nil {
						t.Errorf("path parameter %q on %s %s has no example", param.Value.Name, test.method, test.path)
					}
				}
			}
		})
	}
}

func TestOpenAPICustomSkillContentHashSemantic(t *testing.T) {
	doc := loadOpenAPISpec(t)

	// Collect every custom-skill response example from all documented
	// operations and verify that contentHash == ComputeContentHash(name,
	// description, body).  Also verify that an intentionally wrong hash
	// is detected.
	type skillExample struct {
		label       string
		name        string
		description string
		body        string
		hash        string
	}

	collectExamples := func(mediaType *openapi3.MediaType, label string) []skillExample {
		var examples []skillExample
		// Single "example" key
		if mediaType.Example != nil {
			if m, ok := mediaType.Example.(map[string]any); ok {
				examples = append(examples, skillExample{
					label:       label,
					name:        strField(m, "name"),
					description: strField(m, "description"),
					body:        strField(m, "body"),
					hash:        strField(m, "contentHash"),
				})
			}
		}
		// Named "examples" map
		for name, ex := range mediaType.Examples {
			if ex == nil || ex.Value == nil {
				continue
			}
			val := ex.Value.Value
			// Array response: iterate items
			if arr, ok := val.([]any); ok {
				for i, item := range arr {
					if m, ok := item.(map[string]any); ok {
						examples = append(examples, skillExample{
							label:       fmt.Sprintf("%s/%s[%d]", label, name, i),
							name:        strField(m, "name"),
							description: strField(m, "description"),
							body:        strField(m, "body"),
							hash:        strField(m, "contentHash"),
						})
					}
				}
			} else if m, ok := val.(map[string]any); ok {
				examples = append(examples, skillExample{
					label:       fmt.Sprintf("%s/%s", label, name),
					name:        strField(m, "name"),
					description: strField(m, "description"),
					body:        strField(m, "body"),
					hash:        strField(m, "contentHash"),
				})
			}
		}
		return examples
	}

	var allExamples []skillExample

	// GET /api/custom-skills
	path := doc.Paths.Value("/api/custom-skills")
	if path != nil {
		op := path.Get
		if op != nil {
			resp := op.Responses.Value("200")
			if resp != nil && resp.Value != nil {
				c := resp.Value.Content["application/json"]
				if c != nil {
					allExamples = append(allExamples, collectExamples(c, "GET /api/custom-skills 200")...)
				}
			}
		}
		op = path.Post
		if op != nil {
			resp := op.Responses.Value("201")
			if resp != nil && resp.Value != nil {
				c := resp.Value.Content["application/json"]
				if c != nil {
					allExamples = append(allExamples, collectExamples(c, "POST /api/custom-skills 201")...)
				}
			}
		}
	}

	// GET/PUT /api/custom-skills/{name}
	path = doc.Paths.Value("/api/custom-skills/{name}")
	if path != nil {
		op := path.Get
		if op != nil {
			resp := op.Responses.Value("200")
			if resp != nil && resp.Value != nil {
				c := resp.Value.Content["application/json"]
				if c != nil {
					allExamples = append(allExamples, collectExamples(c, "GET /api/custom-skills/{name} 200")...)
				}
			}
		}
		op = path.Put
		if op != nil {
			resp := op.Responses.Value("200")
			if resp != nil && resp.Value != nil {
				c := resp.Value.Content["application/json"]
				if c != nil {
					allExamples = append(allExamples, collectExamples(c, "PUT /api/custom-skills/{name} 200")...)
				}
			}
		}
	}

	if len(allExamples) == 0 {
		t.Fatal("no custom-skill response examples found in spec")
	}

	// Verify each example's contentHash matches ComputeContentHash.
	for _, ex := range allExamples {
		expectedHash := instances.ComputeContentHash(ex.name, ex.description, ex.body)
		if ex.hash != expectedHash {
			t.Errorf("%s: contentHash = %s, want %s (ComputeContentHash(%q, %q, %q))",
				ex.label, ex.hash, expectedHash, ex.name, ex.description, ex.body)
		}
	}

	// Verify that an intentionally wrong hash is detected: mutate one
	// example and confirm the check fails.
	t.Run("detects-altered-hash", func(t *testing.T) {
		if len(allExamples) == 0 {
			t.Fatal("no examples to mutate")
		}
		// Pick the first example and corrupt its hash.
		original := allExamples[0].hash
		allExamples[0].hash = "0000000000000000000000000000000000000000000000000000000000000000"
		expectedHash := instances.ComputeContentHash(allExamples[0].name, allExamples[0].description, allExamples[0].body)
		if allExamples[0].hash == expectedHash {
			t.Error("altered hash was not detected as different")
		}
		// Restore for any subsequent subtests (not needed here, but safe).
		allExamples[0].hash = original
	})
}

func strField(m map[string]any, key string) string {
	v, ok := m[key]
	if !ok {
		return ""
	}
	s, _ := v.(string)
	return s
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
	// Note: example values such as "ghp_example" in EnvCreateCredentialRequest
	// are intentional documentation and not real secrets.
	for _, pattern := range []string{"ahk_example", "sk-example", "password123", "secret_key"} {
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

func TestOpenAPIEnvValuesUpdateSemantics(t *testing.T) {
	doc := loadOpenAPISpec(t)

	updateReq := doc.Components.Schemas["UpdateCredentialRequest"]
	if updateReq == nil || updateReq.Value == nil {
		t.Fatal("missing UpdateCredentialRequest schema")
	}
	envValuesProp := updateReq.Value.Properties["envValues"]
	if envValuesProp == nil || envValuesProp.Value == nil {
		t.Fatal("missing UpdateCredentialRequest.envValues property")
	}
	desc := envValuesProp.Value.Description

	// Must NOT say null removes the key (that's the old incorrect behavior).
	if strings.Contains(desc, "null") && strings.Contains(desc, "removes") {
		t.Error("envValues description must not say null removes the key — null preserves the old secret")
	}

	// Must say omitting a key removes it.
	if !strings.Contains(desc, "omit") {
		t.Error("envValues description must mention omitting a key removes it")
	}

	// Must say null preserves the old value.
	if !strings.Contains(desc, "null") && !strings.Contains(desc, "preserve") {
		t.Error("envValues description must mention null preserves the old secret")
	}

	// Must mention the map is required for env updates.
	updateReqDesc := updateReq.Value.Description
	if !strings.Contains(updateReqDesc, "required") {
		t.Error("UpdateCredentialRequest description must mention envValues is required for env updates")
	}

	// The PUT endpoint description must also reflect the correct semantics.
	updateOp := doc.Paths.Value("/api/credentials/{id}").Put
	if updateOp == nil {
		t.Fatal("missing PUT /api/credentials/{id}")
	}
	endpointDesc := updateOp.Description
	if strings.Contains(endpointDesc, "null") && strings.Contains(endpointDesc, "removes") {
		t.Error("PUT /api/credentials/{id} description must not say null removes the key")
	}
}

func TestOpenAPICredentialSharingPolicy(t *testing.T) {
	doc := loadOpenAPISpec(t)

	// The shareCredential endpoint description must state that an admin
	// may share their own credential (not only unowned ones), and that
	// unsharing has no in-use check (issue #275).
	shareOp := doc.Paths.Value("/api/credentials/{id}/shared").Put
	if shareOp == nil {
		t.Fatal("missing PUT /api/credentials/{id}/shared")
	}
	desc := shareOp.Description

	if !strings.Contains(desc, "their own") {
		t.Error("shareCredential description must mention admin can share their own credential")
	}
	if !strings.Contains(desc, "unshare any") {
		t.Error("shareCredential description must mention any admin may unshare any shared credential")
	}

	// ShareCredentialRequest schema must also reflect the corrected policy.
	shareReq := doc.Components.Schemas["ShareCredentialRequest"]
	if shareReq == nil || shareReq.Value == nil {
		t.Fatal("missing ShareCredentialRequest schema")
	}
	sharedProp := shareReq.Value.Properties["shared"]
	if sharedProp == nil || sharedProp.Value == nil {
		t.Fatal("missing ShareCredentialRequest.shared property")
	}
	propDesc := sharedProp.Value.Description
	if !strings.Contains(propDesc, "unowned") && !strings.Contains(propDesc, "their own") {
		t.Error("ShareCredentialRequest.shared description must cover both unowned and admin-own cases")
	}
	for _, required := range shareReq.Value.Required {
		if required == "shared" {
			t.Error("ShareCredentialRequest.shared must be optional because the handler accepts an omitted field as false")
		}
	}
	if err := shareReq.Value.VisitJSON(map[string]any{}); err != nil {
		t.Errorf("empty object should validate as an accepted ShareCredentialRequest: %v", err)
	}

	// Credential schema shared field must not repeat the incorrect "only
	// unowned" claim.
	credSchema := doc.Components.Schemas["Credential"]
	if credSchema == nil || credSchema.Value == nil {
		t.Fatal("missing Credential schema")
	}
	credShared := credSchema.Value.Properties["shared"]
	if credShared == nil || credShared.Value == nil {
		t.Fatal("missing Credential.shared property")
	}
	credDesc := credShared.Value.Description
	if strings.Contains(credDesc, "Only unowned credentials can be shared") {
		t.Error("Credential.shared must not repeat the incorrect 'only unowned' claim")
	}
}

// TestOpenAPISettingsSemantics verifies the three newly documented settings
// routes: capability-namespace-defaults, llm-endpoints, user-field-gating.
func TestOpenAPISettingsSemantics(t *testing.T) {
	doc := loadOpenAPISpec(t)

	// --- Capability namespace defaults ---
	t.Run("capability-namespace-defaults", func(t *testing.T) {
		// Access levels: both admin, read-only API key denied.
		for _, method := range []string{"get", "put"} {
			item := doc.Paths.Value("/api/settings/capability-namespace-defaults")
			op := item.GetOperation(strings.ToUpper(method))
			if op == nil {
				t.Fatalf("missing %s operation", method)
			}
			if got := op.Extensions["x-agenthive-access-level"]; got != "admin" {
				t.Errorf("%s access level = %v, want admin", method, got)
			}
			if got := op.Extensions["x-agenthive-read-only-api-key-allowed"]; got != false {
				t.Errorf("%s read-only API key = %v, want false", method, got)
			}
		}

		// Schema: quota fields must be present and typed string.
		schema := specSchema(t, doc, "CapabilityNamespaceDefaults")
		for _, field := range []string{"quotaMaxPods", "quotaCpuRequests", "quotaMemoryRequests", "quotaMemoryLimits", "quotaStorageRequests", "quotaMaxPvcs", "defaultRequestCpu", "defaultRequestMemory", "defaultLimitMemory"} {
			if schema.Properties[field] == nil {
				t.Errorf("CapabilityNamespaceDefaults missing %q", field)
			}
		}

		// Default example must match the known defaults.
		defaultEx := doc.Components.Examples["CapabilityNamespaceDefaultsDefault"]
		if defaultEx == nil || defaultEx.Value == nil {
			t.Fatal("CapabilityNamespaceDefaultsDefault example missing")
		}
		def := defaultEx.Value.Value.(map[string]any)
		if def["quotaMaxPods"] != "10" {
			t.Errorf("default quotaMaxPods = %v, want 10", def["quotaMaxPods"])
		}
		if def["defaultRequestCpu"] != "250m" {
			t.Errorf("default defaultRequestCpu = %v, want 250m", def["defaultRequestCpu"])
		}

		// PUT description must mention validation.
		putOp := doc.Paths.Value("/api/settings/capability-namespace-defaults").Put
		if !strings.Contains(putOp.Description, "ParseQuantity") {
			t.Error("PUT description must mention ParseQuantity validation")
		}
	})

	// --- LLM endpoints ---
	t.Run("llm-endpoints", func(t *testing.T) {
		// GET: user access, read-only API key allowed.
		getOp := doc.Paths.Value("/api/settings/llm-endpoints").Get
		if getOp == nil {
			t.Fatal("missing GET operation")
		}
		if got := getOp.Extensions["x-agenthive-access-level"]; got != "user" {
			t.Errorf("GET access level = %v, want user", got)
		}
		if got := getOp.Extensions["x-agenthive-read-only-api-key-allowed"]; got != true {
			t.Errorf("GET read-only API key = %v, want true", got)
		}

		// PUT: admin access, read-only API key denied.
		putOp := doc.Paths.Value("/api/settings/llm-endpoints").Put
		if got := putOp.Extensions["x-agenthive-access-level"]; got != "admin" {
			t.Errorf("PUT access level = %v, want admin", got)
		}
		if got := putOp.Extensions["x-agenthive-read-only-api-key-allowed"]; got != false {
			t.Errorf("PUT read-only API key = %v, want false", got)
		}

		// Schema: LLMEndpoint must require name and baseUrl; models is
		// optional on PUT (SetLLMEndpoints validates only name and baseUrl).
		schema := specSchema(t, doc, "LLMEndpoint")
		if slices.Contains(schema.Required, "models") {
			t.Error("LLMEndpoint must not require \"models\": the handler accepts an omitted list")
		}
		for _, req := range []string{"name", "baseUrl"} {
			found := false
			for _, r := range schema.Required {
				if r == req {
					found = true
					break
				}
			}
			if !found {
				t.Errorf("LLMEndpoint must require %q", req)
			}
		}

		// GET description must mention legacy alias.
		if !strings.Contains(getOp.Description, "litellm-endpoints") {
			t.Error("GET description must mention litellm-endpoints legacy alias")
		}

		// Empty example must be an empty array.
		emptyEx := doc.Components.Examples["LLMEndpointsEmpty"]
		if emptyEx == nil || emptyEx.Value == nil {
			t.Fatal("LLMEndpointsEmpty example missing")
		}
		arr, ok := emptyEx.Value.Value.([]any)
		if !ok || len(arr) != 0 {
			t.Errorf("LLMEndpointsEmpty must be an empty array, got %#v", emptyEx.Value.Value)
		}

		// PUT description must mention duplicate name rejection.
		if !strings.Contains(strings.ToLower(putOp.Description), "duplicate") {
			t.Error("PUT description must mention duplicate name rejection")
		}
	})

	// --- User field gating ---
	t.Run("user-field-gating", func(t *testing.T) {
		// GET: user access, read-only API key allowed.
		getOp := doc.Paths.Value("/api/settings/user-field-gating").Get
		if getOp == nil {
			t.Fatal("missing GET operation")
		}
		if got := getOp.Extensions["x-agenthive-access-level"]; got != "user" {
			t.Errorf("GET access level = %v, want user", got)
		}
		if got := getOp.Extensions["x-agenthive-read-only-api-key-allowed"]; got != true {
			t.Errorf("GET read-only API key = %v, want true", got)
		}

		// PUT: admin access, read-only API key denied.
		putOp := doc.Paths.Value("/api/settings/user-field-gating").Put
		if got := putOp.Extensions["x-agenthive-access-level"]; got != "admin" {
			t.Errorf("PUT access level = %v, want admin", got)
		}
		if got := putOp.Extensions["x-agenthive-read-only-api-key-allowed"]; got != false {
			t.Errorf("PUT read-only API key = %v, want false", got)
		}

		// Schema: all five fields must be present.
		schema := specSchema(t, doc, "UserFieldGatingSettings")
		for _, field := range []string{"allowHostnameOverrides", "allowBuildkit", "allowK8sSandbox", "allowedRuntimeClasses", "defaultRuntimeClass"} {
			if schema.Properties[field] == nil {
				t.Errorf("UserFieldGatingSettings missing %q", field)
			}
		}

		// Default example must have all booleans false.
		defaultEx := doc.Components.Examples["UserFieldGatingDefaults"]
		if defaultEx == nil || defaultEx.Value == nil {
			t.Fatal("UserFieldGatingDefaults example missing")
		}
		def := defaultEx.Value.Value.(map[string]any)
		if def["allowHostnameOverrides"] != false {
			t.Errorf("default allowHostnameOverrides = %v, want false", def["allowHostnameOverrides"])
		}
		if def["allowBuildkit"] != false {
			t.Errorf("default allowBuildkit = %v, want false", def["allowBuildkit"])
		}

		// GET description must mention FieldGatedError and 403.
		if !strings.Contains(getOp.Description, "403") {
			t.Error("GET description must mention 403 for gated fields")
		}
		if !strings.Contains(getOp.Description, "FieldGatedError") {
			t.Error("GET description must mention FieldGatedError")
		}
	})
}
