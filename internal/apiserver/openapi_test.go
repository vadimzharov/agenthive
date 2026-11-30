package apiserver

import (
	"io/fs"
	"net/http"
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/vadimzharov/agenthive/api/openapi"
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
	"POST /api/instances/check":                       {"POST /api/instances/check", "pre-flight check"},
	"GET /api/instances/{id}/tasks":                   {"GET /api/instances/{id}/tasks", "task operations"},
	"POST /api/instances/{id}/tasks":                  {"POST /api/instances/{id}/tasks", "task operations"},
	"GET /api/instances/{id}/tasks/{taskId}":          {"GET /api/instances/{id}/tasks/{taskId}", "task operations"},
	"GET /api/instances/{id}/tasks/{taskId}/output":   {"GET /api/instances/{id}/tasks/{taskId}/output", "task output stream"},
	"GET /api/instances/{id}/tasks/{taskId}/logs":     {"GET /api/instances/{id}/tasks/{taskId}/logs", "task log stream"},
	"DELETE /api/instances/{id}/tasks/{taskId}":       {"DELETE /api/instances/{id}/tasks/{taskId}", "task operations"},
	"GET /api/instances/{id}/details":                 {"GET /api/instances/{id}/details", "instance details"},
	"POST /api/instances/{id}/check":                  {"POST /api/instances/{id}/check", "pre-flight check"},
	"DELETE /api/instances/{id}":                      {"DELETE /api/instances/{id}", "instance lifecycle"},
	"PUT /api/instances/{id}/deletion-protection":     {"PUT /api/instances/{id}/deletion-protection", "instance lifecycle"},
	"POST /api/instances/{id}/restart":                {"POST /api/instances/{id}/restart", "instance lifecycle"},
	"POST /api/instances/{id}/rerun":                  {"POST /api/instances/{id}/rerun", "instance lifecycle"},
	"POST /api/instances/{id}/workspace":              {"POST /api/instances/{id}/workspace", "workspace operations"},
	"GET /api/instances/{id}/workspace":               {"GET /api/instances/{id}/workspace", "workspace operations"},
	"DELETE /api/instances/{id}/workspace":            {"DELETE /api/instances/{id}/workspace", "workspace operations"},
	"GET /api/instances/{id}/workspace/shell":         {"GET /api/instances/{id}/workspace/shell", "workspace shell stream"},
	"POST /api/instances/{id}/update":                 {"POST /api/instances/{id}/update", "instance lifecycle"},
	"POST /api/instances/{id}/stop":                   {"POST /api/instances/{id}/stop", "instance lifecycle"},
	"POST /api/instances/{id}/start":                  {"POST /api/instances/{id}/start", "instance lifecycle"},
	"GET /api/instances/{id}/stop-preview":            {"GET /api/instances/{id}/stop-preview", "instance lifecycle"},
	"POST /api/instances/update-all":                  {"POST /api/instances/update-all", "instance lifecycle"},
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
	const maxAllowlist = 100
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
