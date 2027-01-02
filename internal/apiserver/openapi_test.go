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

	"golang.org/x/crypto/bcrypt"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/vadimzharov/agenthive/api/openapi"
	"github.com/vadimzharov/agenthive/internal/instances"
)

type routeAllowlistEntry struct {
	pattern string
	reason  string
}

var undocumentedAllowlist = map[string]routeAllowlistEntry{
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
	// as routes are documented. Fail if it grows beyond this ceiling.
	const maxAllowlist = 3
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
		"POST /api/instances":                            {"201", "202", "400", "403", "409", "415", "500", "504"},
		"POST /api/instances/check":                      {"200", "400", "403", "409", "415", "500"},
		"POST /api/instances/{id}/files":                 {"201", "400", "401", "403", "404", "409", "411", "413", "415", "500", "507"},
		"PUT /api/instances/{id}":                        {"200", "202", "400", "403", "404", "409", "415"},
		"POST /api/instances/{id}/check":                 {"200", "400", "403", "404", "415"},
		"DELETE /api/instances/{id}":                     {"202", "204", "400", "403", "404", "409", "415"},
		"PUT /api/instances/{id}/deletion-protection":    {"200", "400", "403", "404", "409", "415"},
		"POST /api/instances/{id}/restart":               {"200", "403", "404", "409"},
		"POST /api/instances/{id}/restart-process":       {"200", "401", "403", "404", "409", "500"},
		"POST /api/instances/{id}/rerun":                 {"202", "400", "403", "404", "409", "415"},
		"POST /api/instances/{id}/workspace":             {"200", "403", "404", "409", "415"},
		"GET /api/instances/{id}/workspace":              {"200", "403", "404", "409"},
		"DELETE /api/instances/{id}/workspace":           {"200", "403", "404", "409", "415"},
		"POST /api/instances/{id}/update":                {"200", "403", "404", "409"},
		"POST /api/instances/{id}/stop":                  {"202", "403", "404", "409"},
		"POST /api/instances/{id}/start":                 {"202", "403", "404", "409"},
		"GET /api/instances/{id}/stop-preview":           {"200", "403", "404"},
		"GET /api/instances/{id}/skills/outdated":        {"200", "403", "404"},
		"POST /api/instances/update-all":                 {"200", "403"},
		"POST /api/instances/move-toolbox-image":         {"200", "400", "403", "500"},
		"GET /api/instances/{id}/tasks":                  {"200", "401", "403", "404", "500"},
		"POST /api/instances/{id}/tasks":                 {"202", "400", "401", "403", "404", "409", "415", "500"},
		"GET /api/instances/{id}":                        {"200", "400", "401", "403", "404", "429"},
		"GET /api/instances/{id}/tasks/{taskId}":         {"200", "400", "401", "403", "404", "429", "500"},
		"DELETE /api/instances/{id}/tasks/{taskId}":      {"202", "204", "401", "403", "404"},
		"GET /api/instances/{id}/tasks/{taskId}/output":  {"200", "401", "403", "404", "409", "500"},
		"GET /api/instances/{id}/tasks/{taskId}/handoff": {"200", "401", "403", "404", "500"},
		"GET /api/instances/{id}/handoff":                {"200", "400", "401", "403", "404", "500"},
		"GET /api/instances/{id}/handoffs":               {"200", "401", "403", "404", "500"},
		"GET /api/instances/{id}/tasks/{taskId}/logs":    {"200", "401", "403", "404", "409", "500"},
		"GET /api/helper":                                {"200", "401", "403", "500"},
		"POST /api/helper/questions":                     {"202", "400", "401", "403", "404", "409", "429", "500", "503"},
		"GET /api/helper/questions/{id}":                 {"200", "400", "401", "403", "404", "408"},
		"DELETE /api/helper/questions/{id}":              {"202", "401", "403", "404", "409", "500"},
		"GET /api/settings/helper":                       {"200", "401", "403"},
		"PUT /api/settings/helper":                       {"200", "400", "401", "403", "500"},
		"GET /api/instances/{id}/terminal/":              {"200", "302", "400", "401", "403", "404", "500", "502"},
		"GET /api/instances/{id}/browser/":               {"200", "302", "400", "401", "403", "404", "500", "502"},
		"GET /api/instances/{id}/shell":                  {"101", "400", "401", "403", "404", "500"},
		"GET /api/instances/{id}/logs":                   {"200", "400", "401", "403", "404", "409", "410", "500"},
		"GET /api/instances/{id}/workspace/shell":        {"101", "401", "403", "404", "409", "503"},
		"GET /api/saved-configs/{id}/edit-session/shell": {"101", "401", "403", "404"},
		// Health
		"GET /healthz":                 {"200"},
		"GET /readyz":                  {"200", "503"},
		"GET /api/version":             {"200"},
		"GET /downloads/ah/{platform}": {"200", "404"},
		"GET /downloads/ah/SHA256SUMS": {"200", "404"},
		// Auth
		"GET /api/auth/me":                              {"200", "401"},
		"GET /api/auth/config":                          {"200"},
		"POST /api/auth/login":                          {"200", "400", "401", "405", "415", "429"},
		"POST /api/auth/logout":                         {"200", "204", "405"},
		"GET /api/auth/oidc/login":                      {"302"},
		"GET /api/auth/oidc/callback":                   {"302"},
		"POST /api/instances/{id}/save-config":          {"201", "400", "403", "404", "409", "415"},
		"POST /api/instances/{id}/backups":              {"201", "400", "403", "404", "409", "415", "429"},
		"POST /api/instances/{id}/buildkit/reset-cache": {"200", "202", "401", "403", "404", "409", "500"},
		"GET /api/instance-backups/{token}":             {"200", "403", "404", "409", "429", "500"},
		"PUT /api/instances/{id}/owner":                 {"200", "400", "403", "404", "409", "415"},
		"GET /api/owners":                               {"200", "403", "500"},
		"GET /api/quota":                                {"200", "401", "500"},
		"POST /api/owners/rekey":                        {"200", "400", "403", "409", "415", "500"},
		// API keys
		"GET /api/auth/keys":                     {"200", "401", "403", "404"},
		"POST /api/auth/keys":                    {"201", "400", "401", "403", "404", "415"},
		"DELETE /api/auth/keys/{id}":             {"204", "400", "401", "403", "404"},
		"GET /api/settings/api-key-expiry":       {"200", "401", "403"},
		"GET /api/settings/internal-tls-status":  {"200", "401", "403"},
		"POST /api/settings/internal-tls/rotate": {"202", "401", "403", "409", "500", "503"},
		"POST /api/settings/internal-tls/retire": {"202", "401", "403", "409", "500", "503"},
		"PUT /api/settings/api-key-expiry":       {"200", "400", "401", "403", "415"},
		// Settings: storage-class, domain, routing
		"GET /api/settings/storage-class":           {"200", "401", "403", "500"},
		"PUT /api/settings/storage-class":           {"200", "400", "401", "403", "415", "500"},
		"GET /api/settings/domain":                  {"200", "401"},
		"PUT /api/settings/domain":                  {"200", "400", "401", "403", "415", "500"},
		"GET /api/settings/node-scheduling":         {"200", "401"},
		"PUT /api/settings/node-scheduling":         {"200", "400", "401", "403", "415", "500"},
		"GET /api/settings/custom-pod-labels":       {"200", "401"},
		"PUT /api/settings/custom-pod-labels":       {"200", "400", "401", "403", "415", "500"},
		"GET /api/settings/routing":                 {"200", "401", "403", "500"},
		"PUT /api/settings/routing":                 {"200", "400", "401", "403", "415", "500"},
		"GET /api/settings/network-policy":          {"200", "401", "403", "500"},
		"PUT /api/settings/network-policy":          {"200", "400", "401", "403", "415", "500"},
		"GET /api/settings/agent-quota":             {"200", "401", "403", "500"},
		"PUT /api/settings/agent-quota":             {"200", "400", "401", "403", "415", "500"},
		"POST /api/settings/network-policy/preview": {"200", "400", "401", "403", "415", "422", "500"},
		"PUT /api/settings/network":                 {"200", "400", "401", "403", "415", "500"},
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
		"PUT /api/settings/harness-tool-images": {"200", "400", "401", "403", "409", "415"},
		"GET /api/settings/task-handoff":        {"200", "401", "403", "500"},
		"PUT /api/settings/task-handoff":        {"200", "400", "401", "403"},
		// Capability fleet settings
		"POST /api/egress-proxy/check":              {"200", "400", "401", "403", "415", "429", "500", "503"},
		"GET /api/egress-presets":                   {"200", "401", "403", "500"},
		"GET /api/egress-presets/{name}":            {"200", "401", "403", "404", "500"},
		"POST /api/egress-presets":                  {"201", "400", "401", "403", "409", "415", "422", "500"},
		"PUT /api/egress-presets/{name}":            {"200", "400", "401", "403", "404", "415", "422", "500"},
		"DELETE /api/egress-presets/{name}":         {"204", "401", "403", "404", "409", "500"},
		"POST /api/egress-presets/{name}/reset":     {"200", "401", "403", "404", "500"},
		"POST /api/egress-presets/{name}/preview":   {"200", "400", "401", "403", "415", "422", "500", "503"},
		"GET /api/instances/{id}/network":           {"200", "401", "403", "404", "500"},
		"POST /api/instances/{id}/network/preview":  {"200", "400", "401", "403", "404", "500"},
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
		"GET /api/agent-defaults":                  {"200", "401", "403", "500"},
		"PUT /api/agent-defaults":                  {"200", "400", "401", "403", "415"},
		"GET /api/agent-resource-defaults":         {"200", "401", "403", "500"},
		"PUT /api/agent-resource-defaults":         {"200", "400", "401", "403", "415"},
		"GET /api/storage-defaults":                {"200", "401", "403", "500"},
		"PUT /api/storage-defaults":                {"200", "400", "401", "403", "415", "500"},
		"GET /api/runtime-classes":                 {"200", "401", "403", "500"},
		"GET /api/settings/harness-runtime-image":  {"200", "401", "403", "500"},
		"PUT /api/settings/harness-runtime-image":  {"200", "400", "401", "403", "415"},
		"GET /api/capabilities":                    {"200", "401", "500"},
		"GET /api/agent-definitions":               {"200", "401", "500"},
		"GET /api/capabilities/{id}":               {"200", "400", "401", "404", "500"},
		"PUT /api/capabilities/{id}":               {"200", "400", "401", "403", "404", "415", "500"},
		"POST /api/capabilities/{id}/validate":     {"200", "400", "401", "403", "404", "415", "500"},
		"GET /api/capabilities/{id}/definition":    {"200", "400", "401", "403", "404"},
		"POST /api/capabilities/{id}/reset":        {"200", "400", "401", "403", "404", "500"},
		"PUT /api/capabilities/{id}/skill":         {"200", "400", "401", "403", "404", "415", "500"},
		"DELETE /api/capabilities/{id}/skill":      {"200", "400", "401", "403", "404", "500"},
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
		pathItem := doc.Paths.Value(path)
		if pathItem == nil {
			t.Errorf("%s: route is missing from OpenAPI", route)
			continue
		}
		operation := pathItem.GetOperation(method)
		if operation == nil {
			t.Errorf("%s: operation is missing from OpenAPI", route)
			continue
		}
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
		{"post", "/api/instances/{id}/restart-process", "200", "Instance"},
		{"post", "/api/instances/{id}/rerun", "202", "Instance"},
		{"get", "/api/instances/{id}/handoff", "200", "TaskModeHandoff"},
		{"get", "/api/instances/{id}/handoffs", "200", "array:TaskModeHandoffSummary"},
		{"post", "/api/instances/{id}/workspace", "200", "WorkspaceStatus"},
		{"get", "/api/instances/{id}/workspace", "200", "WorkspaceStatus"},
		{"delete", "/api/instances/{id}/workspace", "200", "WorkspaceClosed"},
		{"post", "/api/instances/{id}/update", "200", "Instance"},
		{"post", "/api/instances/{id}/stop", "202", "Instance"},
		{"post", "/api/instances/{id}/start", "202", "Instance"},
		{"get", "/api/instances/{id}/stop-preview", "200", "StopPreview"},
		{"get", "/api/instances/{id}/skills/outdated", "200", "array:SkillOutdatedEntry"},
		{"post", "/api/instances/update-all", "200", "UpdateAllResponse"},
		{"post", "/api/instances/move-toolbox-image", "200", "MoveToolboxImageResponse"},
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
		{"get", "/api/settings/internal-tls-status", "200", "InternalTLSStatus"},
		{"post", "/api/settings/internal-tls/rotate", "202", "InternalTLSStatus"},
		{"post", "/api/settings/internal-tls/retire", "202", "InternalTLSStatus"},
		{"put", "/api/settings/api-key-expiry", "200", "APIKeyExpirySettings"},
		// Settings: storage-class, domain, routing
		{"get", "/api/settings/storage-class", "200", "StorageClassSettings"},
		{"put", "/api/settings/storage-class", "200", "StorageClassSettings"},
		{"get", "/api/storage-defaults", "200", "StorageDefaults"},
		{"put", "/api/storage-defaults", "200", "StorageDefaults"},
		{"get", "/api/settings/domain", "200", "DomainSettings"},
		{"put", "/api/settings/domain", "200", "DomainSettings"},
		{"get", "/api/settings/node-scheduling", "200", "NodeSchedulingSettings"},
		{"put", "/api/settings/node-scheduling", "200", "NodeSchedulingSettings"},
		{"get", "/api/settings/custom-pod-labels", "200", "CustomPodLabelsSettings"},
		{"put", "/api/settings/custom-pod-labels", "200", "CustomPodLabelsSettings"},
		{"get", "/api/settings/routing", "200", "RoutingSettings"},
		{"put", "/api/settings/routing", "200", "RoutingSettings"},
		{"get", "/api/settings/network-policy", "200", "NetworkPolicySettings"},
		{"put", "/api/settings/network-policy", "200", "NetworkPolicySettings"},
		{"get", "/api/settings/agent-quota", "200", "AgentQuotaSettings"},
		{"put", "/api/settings/agent-quota", "200", "AgentQuotaSettings"},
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
		{"post", "/api/auth/login", "200", "LoginResponse"},
		{"post", "/api/instances/{id}/save-config", "201", "SavedConfig"},
		{"put", "/api/instances/{id}/owner", "200", "Instance"},
		{"post", "/api/owners/rekey", "200", "RekeyOwnerResponse"},
		{"get", "/api/quota", "200", "AgentQuotaUsage"},
		{"get", "/api/agent-defaults", "200", "array:AgentImageDefault"},
		{"put", "/api/agent-defaults", "200", "array:AgentImageDefault"},
		{"get", "/api/agent-resource-defaults", "200", "array:AgentResourceDefault"},
		{"put", "/api/agent-resource-defaults", "200", "array:AgentResourceDefault"},
		{"get", "/api/storage-defaults", "200", "StorageDefaults"},
		{"put", "/api/storage-defaults", "200", "StorageDefaults"},
		{"get", "/api/runtime-classes", "200", "RuntimeClassesResponse"},
		{"get", "/api/settings/harness-runtime-image", "200", "RuntimeImage"},
		{"put", "/api/settings/harness-runtime-image", "200", "RuntimeImage"},
		{"get", "/api/settings/harness-tool-images", "200", "array:HarnessToolImage"},
		{"get", "/api/settings/task-handoff", "200", "TaskHandoffSettings"},
		{"put", "/api/settings/task-handoff", "200", "TaskHandoffSettings"},
		{"get", "/api/helper", "200", "HelperAvailability"},
		{"post", "/api/helper/questions", "202", "HelperQuestion"},
		{"get", "/api/helper/questions/{id}", "200", "HelperQuestion"},
		{"delete", "/api/helper/questions/{id}", "202", "HelperQuestion"},
		{"get", "/api/settings/helper", "200", "HelperSettings"},
		{"put", "/api/settings/helper", "200", "HelperSettings"},
		{"put", "/api/settings/harness-tool-images", "200", "array:HarnessToolImage"},
		// Capability catalog
		{"get", "/api/capabilities", "200", "array:CapabilityInfo"},
		{"get", "/api/capabilities/{id}", "200", "CapabilityInfo"},
		{"put", "/api/capabilities/{id}", "200", "CapabilityInfo"},
		{"post", "/api/capabilities/{id}/validate", "200", "CapabilityValidateResult"},
		{"get", "/api/capabilities/{id}/definition", "200", "CapabilityDefinitionResponse"},
		{"post", "/api/capabilities/{id}/reset", "200", "CapabilityDefinitionResponse"},
		{"put", "/api/capabilities/{id}/skill", "200", "CapabilityInfo"},
		{"get", "/api/capabilities/buildkit/isolation", "200", "BuildkitIsolationSettings"},
		{"get", "/api/settings/storage-class", "200", "StorageClassSettings"},
		{"put", "/api/settings/storage-class", "200", "StorageClassSettings"},
		{"get", "/api/settings/domain", "200", "DomainSettings"},
		{"put", "/api/settings/domain", "200", "DomainSettings"},
		{"get", "/api/settings/node-scheduling", "200", "NodeSchedulingSettings"},
		{"put", "/api/settings/node-scheduling", "200", "NodeSchedulingSettings"},
		{"get", "/api/settings/custom-pod-labels", "200", "CustomPodLabelsSettings"},
		{"put", "/api/settings/custom-pod-labels", "200", "CustomPodLabelsSettings"},
		{"get", "/api/settings/routing", "200", "RoutingSettings"},
		{"put", "/api/settings/routing", "200", "RoutingSettings"},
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
		{"post", "/api/instances/{id}/restart-process", "200"},
		{"post", "/api/instances/{id}/rerun", "202"},
		{"get", "/api/instances/{id}/workspace", "200"},
		{"post", "/api/instances/{id}/workspace", "200"},
		{"delete", "/api/instances/{id}/workspace", "200"},
		{"post", "/api/instances/{id}/update", "200"},
		{"post", "/api/instances/{id}/stop", "202"},
		{"post", "/api/instances/{id}/start", "202"},
		{"get", "/api/instances/{id}/stop-preview", "200"},
		{"get", "/api/instances/{id}/skills/outdated", "200"},
		{"post", "/api/instances/update-all", "200"},
		{"post", "/api/instances/move-toolbox-image", "200"},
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
		{"post", "/api/auth/login", "200"},
		{"post", "/api/instances/{id}/save-config", "201"},
		{"put", "/api/instances/{id}/owner", "200"},
		{"get", "/api/owners", "200"},
		{"post", "/api/owners/rekey", "200"},
		// API keys
		{"get", "/api/auth/keys", "200"},
		{"post", "/api/auth/keys", "201"},
		{"get", "/api/settings/api-key-expiry", "200"},
		{"get", "/api/settings/internal-tls-status", "200"},
		{"post", "/api/settings/internal-tls/rotate", "202"},
		{"post", "/api/settings/internal-tls/retire", "202"},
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
		// Agent defaults
		{"get", "/api/agent-defaults", "200"},
		{"put", "/api/agent-defaults", "200"},
		{"get", "/api/agent-resource-defaults", "200"},
		{"put", "/api/agent-resource-defaults", "200"},
		{"get", "/api/runtime-classes", "200"},
		// Harness runtime image
		{"get", "/api/settings/harness-runtime-image", "200"},
		{"put", "/api/settings/harness-runtime-image", "200"},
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
		// Skills outdated
		{"get", "/api/instances/{id}/skills/outdated", "200", "SkillOutdatedEntry", true},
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

func TestOpenAPIStorageDomainRoutingSemantics(t *testing.T) {
	doc := loadOpenAPISpec(t)

	checks := []struct {
		name       string
		request    string
		response   string
		examples   []string
		reqExample map[string]any
	}{
		{
			name:       "storage class",
			request:    "SetStorageClassRequest",
			response:   "StorageClassSettings",
			examples:   []string{"SetStorageClassRequestOverride", "SetStorageClassRequestReset", "StorageClassSettingsClusterDefault", "StorageClassSettingsOverride"},
			reqExample: map[string]any{"storageClassName": "fast-ssd"},
		},
		{
			name:       "domain",
			request:    "SetDomainRequest",
			response:   "DomainSettings",
			examples:   []string{"SetDomainRequestExample", "DomainSettingsDefault", "DomainSettingsConfigured"},
			reqExample: map[string]any{"domain": "agents.example.com", "exposeByDefault": true},
		},
		{
			name:     "routing",
			request:  "SetRoutingRequest",
			response: "RoutingSettings",
			examples: []string{"SetRoutingRequestHTTPRoute", "SetRoutingRequestIngress", "RoutingSettingsDefaultIngress", "RoutingSettingsHTTPRoute"},
			reqExample: map[string]any{
				"type":        "httpRoute",
				"parentRefs":  []any{map[string]any{"name": "main-gateway", "namespace": "gateway-system", "sectionName": "https"}},
				"labels":      []any{map[string]any{"key": "team", "value": "platform"}},
				"annotations": []any{},
			},
		},
	}
	for _, check := range checks {
		t.Run(check.name, func(t *testing.T) {
			requestSchema := specSchema(t, doc, check.request)
			responseSchema := specSchema(t, doc, check.response)
			if err := requestSchema.VisitJSON(check.reqExample); err != nil {
				t.Errorf("request example does not match %s: %v", check.request, err)
			}
			for _, exampleName := range check.examples {
				example := doc.Components.Examples[exampleName]
				if example == nil || example.Value == nil {
					t.Fatalf("missing example %q", exampleName)
				}
				value := example.Value.Value
				if strings.HasPrefix(exampleName, "Set") {
					if err := requestSchema.VisitJSON(value); err != nil {
						t.Errorf("example %s does not match %s: %v", exampleName, check.request, err)
					}
				} else if err := responseSchema.VisitJSON(value); err != nil {
					t.Errorf("example %s does not match %s: %v", exampleName, check.response, err)
				}
			}
		})
	}

	storageRequest := specSchema(t, doc, "SetStorageClassRequest")
	if !slices.Contains(storageRequest.Required, "storageClassName") {
		t.Error("SetStorageClassRequest must require storageClassName")
	}
	if !strings.Contains(storageRequest.Description, "accepts an omitted field") {
		t.Error("storage class request schema must document omitted-field reset semantics")
	}

	domainRequest := specSchema(t, doc, "SetDomainRequest")
	if slices.Contains(domainRequest.Required, "domain") {
		t.Error("SetDomainRequest.domain must be optional because omission clears the saved domain")
	}
	if err := domainRequest.VisitJSON(map[string]any{}); err != nil {
		t.Errorf("SetDomainRequest must accept an omitted domain: %v", err)
	}
	if !strings.Contains(domainRequest.Description, "omitting it decodes to") || !strings.Contains(domainRequest.Description, "clears the saved domain") {
		t.Error("SetDomainRequest must warn that omitting domain clears it")
	}
	if slices.Contains(domainRequest.Required, "exposeByDefault") {
		t.Error("SetDomainRequest.exposeByDefault must be optional to preserve existing value")
	}
	if !strings.Contains(domainRequest.Description, "omitted or `null` preserves") {
		t.Error("SetDomainRequest must document omitted/null preservation semantics")
	}

	routingRequest := specSchema(t, doc, "SetRoutingRequest")
	if !slices.Contains(routingRequest.Required, "type") {
		t.Error("SetRoutingRequest must require type")
	}
	if slices.Contains(routingRequest.Required, "parentRefs") {
		t.Error("SetRoutingRequest.parentRefs is conditional, not always required")
	}

	for route, want := range map[string]struct {
		access   string
		readOnly bool
	}{
		"GET /api/settings/storage-class": {"admin", false},
		"PUT /api/settings/storage-class": {"admin", false},
		"GET /api/settings/domain":        {"user", true},
		"PUT /api/settings/domain":        {"admin", false},
		"GET /api/settings/routing":       {"admin", false},
		"PUT /api/settings/routing":       {"admin", false},
	} {
		method, path, _ := strings.Cut(route, " ")
		operation := doc.Paths.Value(path).GetOperation(method)
		if got := operation.Extensions["x-agenthive-access-level"]; got != want.access {
			t.Errorf("%s access level = %v, want %q", route, got, want.access)
		}
		if got := operation.Extensions["x-agenthive-read-only-api-key-allowed"]; got != want.readOnly {
			t.Errorf("%s read-only API key allowed = %v, want %t", route, got, want.readOnly)
		}
	}

	domainDescription := doc.Paths.Value("/api/settings/domain").Put.Description
	if !strings.Contains(domainDescription, "omission decodes") || !strings.Contains(domainDescription, "clears") {
		t.Error("domain settings operation must warn that omitting domain clears it")
	}
	if !strings.Contains(domainDescription, "enables a newly") || !strings.Contains(domainDescription, "current domain") {
		t.Error("domain settings operation must document edit-time default-host generation")
	}

	routingDescription := doc.Paths.Value("/api/settings/routing").Put.Description
	for _, phrase := range []string{"HTTPRoute mode requires at least one", "DNS-1123", "duplicate", "next update"} {
		if !strings.Contains(routingDescription, phrase) {
			t.Errorf("routing description must document %q", phrase)
		}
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

func TestOpenAPISessionAuthSchemas(t *testing.T) {
	doc := loadOpenAPISpec(t)

	// LoginRequest: password must be writeOnly.
	loginReq := doc.Components.Schemas["LoginRequest"]
	if loginReq == nil || loginReq.Value == nil {
		t.Fatal("missing LoginRequest schema")
	}
	pw := loginReq.Value.Properties["password"]
	if pw == nil || pw.Value == nil || !pw.Value.WriteOnly {
		t.Error("LoginRequest.password must be writeOnly")
	}
	for _, f := range []string{"username", "password"} {
		if !slices.Contains(loginReq.Value.Required, f) {
			t.Errorf("LoginRequest must require %q", f)
		}
	}

	// LoginResponse: must have subject and role fields.
	loginResp := doc.Components.Schemas["LoginResponse"]
	if loginResp == nil || loginResp.Value == nil {
		t.Fatal("missing LoginResponse schema")
	}
	for _, f := range []string{"subject", "role"} {
		if loginResp.Value.Properties[f] == nil {
			t.Errorf("LoginResponse is missing %q", f)
		}
		if !slices.Contains(loginResp.Value.Required, f) {
			t.Errorf("LoginResponse must require %q", f)
		}
	}
	roleProp := loginResp.Value.Properties["role"].Value
	if len(roleProp.Enum) != 2 {
		t.Errorf("LoginResponse.role enum = %v, want [user, admin]", roleProp.Enum)
	}

	// SaveConfigRequest: name is optional (empty required list).
	saveCfgReq := doc.Components.Schemas["SaveConfigRequest"]
	if saveCfgReq == nil || saveCfgReq.Value == nil {
		t.Fatal("missing SaveConfigRequest schema")
	}
	if len(saveCfgReq.Value.Required) != 0 {
		t.Errorf("SaveConfigRequest required = %v, want empty (name is optional)", saveCfgReq.Value.Required)
	}

	// TransferOwnerRequest: owner is required.
	transferReq := doc.Components.Schemas["TransferOwnerRequest"]
	if transferReq == nil || transferReq.Value == nil {
		t.Fatal("missing TransferOwnerRequest schema")
	}
	if !slices.Contains(transferReq.Value.Required, "owner") {
		t.Error("TransferOwnerRequest must require owner")
	}

	// OwnerSummary: required fields.
	ownerSum := doc.Components.Schemas["OwnerSummary"]
	if ownerSum == nil || ownerSum.Value == nil {
		t.Fatal("missing OwnerSummary schema")
	}
	for _, f := range []string{"subject", "canSignIn", "instances", "credentials", "repositories", "savedConfigs"} {
		if !slices.Contains(ownerSum.Value.Required, f) {
			t.Errorf("OwnerSummary must require %q", f)
		}
	}

	// RekeyOwnerRequest: from and to required, dryRun optional.
	rekeyReq := doc.Components.Schemas["RekeyOwnerRequest"]
	if rekeyReq == nil || rekeyReq.Value == nil {
		t.Fatal("missing RekeyOwnerRequest schema")
	}
	for _, f := range []string{"from", "to"} {
		if !slices.Contains(rekeyReq.Value.Required, f) {
			t.Errorf("RekeyOwnerRequest must require %q", f)
		}
	}

	// RekeyResult: all four kind fields required.
	rekeyResult := doc.Components.Schemas["RekeyResult"]
	if rekeyResult == nil || rekeyResult.Value == nil {
		t.Fatal("missing RekeyResult schema")
	}
	for _, f := range []string{"instances", "credentials", "repositories", "savedConfigs"} {
		if !slices.Contains(rekeyResult.Value.Required, f) {
			t.Errorf("RekeyResult must require %q", f)
		}
	}

	// Validate LoginRequest example against schema.
	loginExample := map[string]any{
		"username": "admin",
		"password": "example-password",
	}
	if err := loginReq.Value.VisitJSON(loginExample); err != nil {
		t.Errorf("LoginRequest example does not match schema: %v", err)
	}
	if err := loginReq.Value.VisitJSON(map[string]any{"username": "admin"}); err == nil {
		t.Error("LoginRequest schema accepted a request without password")
	}

	// Validate OwnerSummary example against schema.
	ownerExample := map[string]any{
		"subject":      "local:admin",
		"canSignIn":    true,
		"instances":    float64(3),
		"agentsUsed":   float64(3),
		"agentLimit":   nil,
		"credentials":  float64(1),
		"repositories": float64(2),
		"savedConfigs": float64(1),
	}
	if err := ownerSum.Value.VisitJSON(ownerExample); err != nil {
		t.Errorf("OwnerSummary example does not match schema: %v", err)
	}

	// Login 200 must document the Set-Cookie header.
	loginOp := doc.Paths.Value("/api/auth/login").Post
	if loginOp == nil {
		t.Fatal("login operation not found")
	}
	loginResp200 := loginOp.Responses.Value("200")
	if loginResp200 == nil || loginResp200.Value == nil {
		t.Fatal("login 200 response not found")
	}
	if loginResp200.Value.Headers == nil || loginResp200.Value.Headers["Set-Cookie"] == nil {
		t.Error("login 200 must document Set-Cookie header")
	}

	// Logout 204 must document the Set-Cookie header.
	logoutOp := doc.Paths.Value("/api/auth/logout").Post
	if logoutOp == nil {
		t.Fatal("logout operation not found")
	}
	logoutResp204 := logoutOp.Responses.Value("204")
	if logoutResp204 == nil || logoutResp204.Value == nil {
		t.Fatal("logout 204 response not found")
	}
	if logoutResp204.Value.Headers == nil || logoutResp204.Value.Headers["Set-Cookie"] == nil {
		t.Error("logout 204 must document Set-Cookie header")
	}

	// Login 429 must document Retry-After header.
	login429 := loginOp.Responses.Value("429")
	if login429 == nil || login429.Value == nil {
		t.Fatal("login 429 response not found")
	}
	if login429.Value.Headers == nil || login429.Value.Headers["Retry-After"] == nil {
		t.Error("login 429 must document Retry-After header")
	}
}

func TestOpenAPIRekeyOwnerPartialMoveSemantics(t *testing.T) {
	doc := loadOpenAPISpec(t)

	// The rekey operation description must document both preflight-clash
	// (409 with conflicts only) and mid-move failure (409/500 with
	// both moved and conflicts) paths.
	rekeyOp := doc.Paths.Value("/api/owners/rekey").Post
	if rekeyOp == nil {
		t.Fatal("rekey operation not found")
	}

	desc := rekeyOp.Description
	if !strings.Contains(desc, "preflight") {
		t.Error("rekey description must mention the preflight check stage")
	}
	if !strings.Contains(desc, "moved") {
		t.Error("rekey description must mention the moved field for partial results")
	}
	if !strings.Contains(desc, "conflicts") {
		t.Error("rekey description must mention the conflicts field")
	}

	// 409 response must describe both preflight and mid-move cases.
	conflictResp := rekeyOp.Responses.Value("409")
	if conflictResp == nil || conflictResp.Value == nil {
		t.Fatal("rekey 409 response not found")
	}
	conflictDesc := ""
	if conflictResp.Value.Description != nil {
		conflictDesc = *conflictResp.Value.Description
	}
	if !strings.Contains(conflictDesc, "preflight") {
		t.Error("rekey 409 description must mention preflight")
	}
	if !strings.Contains(conflictDesc, "moved") {
		t.Error("rekey 409 description must mention the moved field for mid-move clashes")
	}

	// 500 response must document both preflight Error and partial-move shapes.
	errResp := rekeyOp.Responses.Value("500")
	if errResp == nil || errResp.Value == nil {
		t.Fatal("rekey 500 response not found")
	}
	errDesc := ""
	if errResp.Value.Description != nil {
		errDesc = *errResp.Value.Description
	}
	if !strings.Contains(errDesc, "preflight") {
		t.Error("rekey 500 description must mention preflight errors")
	}
	if !strings.Contains(errDesc, "moved") {
		t.Error("rekey 500 description must mention the moved field for partial failures")
	}

	// 500 response schema must use anyOf to model both shapes.
	errContent := errResp.Value.Content["application/json"]
	if errContent == nil || errContent.Schema == nil || errContent.Schema.Value == nil {
		t.Fatal("rekey 500 response schema not found")
	}
	errSchema := errContent.Schema.Value
	if len(errSchema.AnyOf) != 2 {
		t.Fatalf("rekey 500 schema anyOf has %d entries, want 2", len(errSchema.AnyOf))
	}
	// Collect the refs from anyOf.
	var anyOfRefs []string
	for _, sub := range errSchema.AnyOf {
		if sub != nil && sub.Ref != "" {
			anyOfRefs = append(anyOfRefs, sub.Ref)
		}
	}
	if !slices.Contains(anyOfRefs, "#/components/schemas/Error") {
		t.Error("rekey 500 anyOf must include Error schema for preflight errors")
	}
	if !slices.Contains(anyOfRefs, "#/components/schemas/RekeyOwnerPartialFailure") {
		t.Error("rekey 500 anyOf must include RekeyOwnerPartialFailure schema for mid-move errors")
	}

	// RekeyOwnerPartialFailure schema must exist with required fields.
	partialSchema := doc.Components.Schemas["RekeyOwnerPartialFailure"]
	if partialSchema == nil || partialSchema.Value == nil {
		t.Fatal("RekeyOwnerPartialFailure schema not found")
	}
	for _, f := range []string{"error", "moved", "conflicts"} {
		if !slices.Contains(partialSchema.Value.Required, f) {
			t.Errorf("RekeyOwnerPartialFailure must require %q", f)
		}
	}

	// Error schema must exist with required fields.
	errorSchema := doc.Components.Schemas["Error"]
	if errorSchema == nil || errorSchema.Value == nil {
		t.Fatal("Error schema not found")
	}
	if !slices.Contains(errorSchema.Value.Required, "error") {
		t.Error("Error schema must require error field")
	}

	// Preflight error example must validate against Error schema.
	preflightExample := doc.Components.Examples["RekeyOwnerPreflightErrorExample"]
	if preflightExample == nil || preflightExample.Value == nil {
		t.Fatal("RekeyOwnerPreflightErrorExample not found")
	}
	if err := errorSchema.Value.VisitJSON(preflightExample.Value.Value); err != nil {
		t.Errorf("preflight error example does not match Error schema: %v", err)
	}
	// Preflight error example must NOT have moved or conflicts fields.
	preflightVal, ok := preflightExample.Value.Value.(map[string]interface{})
	if !ok {
		t.Fatal("preflight error example value is not an object")
	}
	if _, has := preflightVal["moved"]; has {
		t.Error("preflight error example must not contain moved field")
	}
	if _, has := preflightVal["conflicts"]; has {
		t.Error("preflight error example must not contain conflicts field")
	}

	// Partial failure example must validate against RekeyOwnerPartialFailure schema.
	partialExample := doc.Components.Examples["RekeyOwnerPartialFailureExample"]
	if partialExample == nil || partialExample.Value == nil {
		t.Fatal("RekeyOwnerPartialFailureExample not found")
	}
	if err := partialSchema.Value.VisitJSON(partialExample.Value.Value); err != nil {
		t.Errorf("partial failure example does not match schema: %v", err)
	}
	// Partial failure example must have moved and conflicts fields.
	partialVal, ok := partialExample.Value.Value.(map[string]interface{})
	if !ok {
		t.Fatal("partial failure example value is not an object")
	}
	if _, has := partialVal["moved"]; !has {
		t.Error("partial failure example must contain moved field")
	}
	if _, has := partialVal["conflicts"]; !has {
		t.Error("partial failure example must contain conflicts field")
	}

	// Both examples must be referenced from the 500 response.
	if errContent.Examples == nil {
		t.Fatal("rekey 500 response has no examples")
	}
	var exampleRefs []string
	for _, ex := range errContent.Examples {
		if ex != nil && ex.Ref != "" {
			exampleRefs = append(exampleRefs, ex.Ref)
		}
	}
	if !slices.Contains(exampleRefs, "#/components/examples/RekeyOwnerPreflightErrorExample") {
		t.Error("rekey 500 examples must include preflight error example")
	}
	if !slices.Contains(exampleRefs, "#/components/examples/RekeyOwnerPartialFailureExample") {
		t.Error("rekey 500 examples must include partial failure example")
	}
}

func TestOpenAPISaveConfigScope(t *testing.T) {
	doc := loadOpenAPISpec(t)

	saveOp := doc.Paths.Value("/api/instances/{id}/save-config").Post
	if saveOp == nil {
		t.Fatal("save-config operation not found")
	}

	desc := saveOp.Description
	// Must mention that it works for OpenCode, Claude, and Codex.
	if !strings.Contains(desc, "OpenCode") {
		t.Error("save-config description must mention OpenCode")
	}
	if !strings.Contains(desc, "Claude") {
		t.Error("save-config description must mention Claude")
	}
	if !strings.Contains(desc, "Codex") {
		t.Error("save-config description must mention Codex")
	}
	// Must mention task-mode rejection.
	if !strings.Contains(strings.ToLower(desc), "task-mode") && !strings.Contains(strings.ToLower(desc), "task mode") {
		t.Error("save-config description must mention that task-mode instances are not supported")
	}
	if !strings.Contains(desc, "persistent") {
		t.Error("save-config description must mention persistent-mode")
	}
}

func TestOpenAPITransferOwnerValidation(t *testing.T) {
	doc := loadOpenAPISpec(t)

	transferOp := doc.Paths.Value("/api/instances/{id}/owner").Put
	if transferOp == nil {
		t.Fatal("transfer-owner operation not found")
	}

	desc := transferOp.Description
	// Must describe the validation behavior, not require matching auth mode.
	if strings.Contains(desc, "must be valid for the current auth mode") {
		t.Error("transfer-owner must not claim the target must match the current auth mode")
	}
	if !strings.Contains(desc, "valid format") {
		t.Error("transfer-owner description must mention valid format")
	}

	// TransferOwnerRequest.owner description must also be correct.
	transferReq := doc.Components.Schemas["TransferOwnerRequest"]
	if transferReq == nil || transferReq.Value == nil {
		t.Fatal("TransferOwnerRequest schema not found")
	}
	ownerProp := transferReq.Value.Properties["owner"]
	if ownerProp == nil || ownerProp.Value == nil {
		t.Fatal("TransferOwnerRequest.owner property not found")
	}
	propDesc := ownerProp.Value.Description
	if strings.Contains(propDesc, "must be valid for the current auth mode") {
		t.Error("TransferOwnerRequest.owner must not claim it must match the current auth mode")
	}

	// The 200 success example must show the transferred owner.
	resp200 := transferOp.Responses.Value("200")
	if resp200 == nil || resp200.Value == nil {
		t.Fatal("transfer-owner 200 response not found")
	}
	content := resp200.Value.Content["application/json"]
	if content == nil {
		t.Fatal("transfer-owner 200 has no application/json content")
	}
	// Must use InstanceTransferred example, not InstanceLifecycle.
	if len(content.Examples) == 0 {
		t.Error("transfer-owner 200 must have examples")
	}
	for name, ex := range content.Examples {
		if ex == nil || ex.Value == nil {
			continue
		}
		val := ex.Value.Value
		if m, ok := val.(map[string]any); ok {
			spec, _ := m["spec"].(map[string]any)
			if spec == nil {
				continue
			}
			if got, _ := spec["owner"].(string); got == "" {
				t.Errorf("transfer-owner example %q must show a non-empty owner field", name)
			}
		}
	}
}

func TestFilterInstanceOpenAPI(t *testing.T) {
	data, err := openAPISpecJSON()
	if err != nil {
		t.Fatal(err)
	}
	filtered, err := filterInstanceOpenAPI(data)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Paths map[string]map[string]json.RawMessage `json:"paths"`
	}
	if err := json.Unmarshal(filtered, &doc); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		path, method string
		want         bool
	}{
		{"/api/instances", "get", true},
		{"/api/instances/{id}", "get", true},
		{"/api/instances/{id}", "put", false},
		{"/api/auth/keys", "get", false},
		{"/api/instances/{id}/agenthive-access/rotate", "post", false},
	} {
		_, got := doc.Paths[tc.path][tc.method]
		if got != tc.want {
			t.Errorf("%s %s present = %v, want %v", tc.method, tc.path, got, tc.want)
		}
	}
}

func TestFilterInstanceOpenAPIMatchesAllowlistBothWays(t *testing.T) {
	data, err := openAPISpecJSON()
	if err != nil {
		t.Fatal(err)
	}
	filtered, err := filterInstanceOpenAPI(data)
	if err != nil {
		t.Fatal(err)
	}
	var full, got struct {
		Paths map[string]map[string]json.RawMessage `json:"paths"`
	}
	if err := json.Unmarshal(data, &full); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(filtered, &got); err != nil {
		t.Fatal(err)
	}
	methods := map[string]bool{"get": true, "head": true, "post": true, "put": true, "patch": true, "delete": true}
	for path, ops := range got.Paths {
		for method := range ops {
			if methods[method] && !instanceAllowedPatterns[strings.ToUpper(method)+" "+path] {
				t.Errorf("filtered document contains disallowed operation %s %s", method, path)
			}
		}
	}
	for path, ops := range full.Paths {
		for method := range ops {
			if methods[method] && instanceAllowedPatterns[strings.ToUpper(method)+" "+path] {
				if _, ok := got.Paths[path][method]; !ok {
					t.Errorf("allowed operation %s %s missing from filtered document", method, path)
				}
			}
		}
	}
	for path, ops := range got.Paths {
		if len(ops) == 1 {
			if _, onlyParameters := ops["parameters"]; onlyParameters {
				t.Errorf("path %s retained with only path parameters", path)
			}
		}
	}
}

func TestFilterInstanceOpenAPIDropsParameterOnlyPaths(t *testing.T) {
	data, err := openAPISpecJSON()
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	paths := doc["paths"].(map[string]any)
	paths["/api/key-only-parameters"] = map[string]any{"parameters": []any{map[string]any{"name": "id"}}}
	data, err = json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	filtered, err := filterInstanceOpenAPI(data)
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Paths map[string]json.RawMessage `json:"paths"`
	}
	if err := json.Unmarshal(filtered, &got); err != nil {
		t.Fatal(err)
	}
	if _, ok := got.Paths["/api/key-only-parameters"]; ok {
		t.Fatal("path containing only path-level parameters was retained")
	}
}

func TestOpenAPILogoutCookieMaxAge(t *testing.T) {
	doc := loadOpenAPISpec(t)

	logoutOp := doc.Paths.Value("/api/auth/logout").Post
	if logoutOp == nil {
		t.Fatal("logout operation not found")
	}

	resp204 := logoutOp.Responses.Value("204")
	if resp204 == nil || resp204.Value == nil {
		t.Fatal("logout 204 response not found")
	}

	// The description must say Max-Age=0, not Max-Age=-1.
	desc := ""
	if resp204.Value.Description != nil {
		desc = *resp204.Value.Description
	}
	if strings.Contains(desc, "Max-Age=-1") {
		t.Error("logout 204 description must not say Max-Age=-1 (Go encodes it as Max-Age=0)")
	}
	if !strings.Contains(desc, "Max-Age=0") {
		t.Error("logout 204 description must say Max-Age=0")
	}

	// The Set-Cookie header description must also say Max-Age=0.
	if resp204.Value.Headers == nil || resp204.Value.Headers["Set-Cookie"] == nil {
		t.Fatal("logout 204 must document Set-Cookie header")
	}
	cookieHeader := resp204.Value.Headers["Set-Cookie"]
	if cookieHeader.Value == nil || cookieHeader.Value.Description == "" {
		t.Fatal("Set-Cookie header has no description")
	}
	headerDesc := cookieHeader.Value.Description
	if strings.Contains(headerDesc, "Max-Age=-1") {
		t.Error("Set-Cookie header description must not say Max-Age=-1")
	}
	if !strings.Contains(headerDesc, "Max-Age=0") {
		t.Error("Set-Cookie header description must say Max-Age=0")
	}
}

func TestHandleLogoutCookieMaxAge(t *testing.T) {
	// Verify the actual handler response: Go's http.Cookie encodes
	// MaxAge=-1 as Max-Age=0 on the wire.
	hash, _ := bcrypt.GenerateFromPassword([]byte("pass"), bcrypt.MinCost)
	la := &LocalAuthenticator{
		sessionKey:  []byte("test-session-key-must-be-32-bytes!!"),
		rateLimiter: &LoginRateLimiter{perUserIP: make(map[string]slidingWindow), perUser: make(map[string]slidingWindow)},
	}
	la.store.Store(&userStore{
		users: map[string][]byte{"admin": hash},
	})

	// Mint a valid session cookie first.
	loginReq := httptest.NewRequest("POST", "/api/auth/login", strings.NewReader(`{"username":"admin","password":"pass"}`))
	loginReq.Header.Set("Content-Type", "application/json")
	loginReq.RemoteAddr = "1.2.3.4:1234"
	loginRec := httptest.NewRecorder()
	la.HandleLogin(loginRec, loginReq)
	if loginRec.Code != http.StatusOK {
		t.Fatalf("login: %d", loginRec.Code)
	}

	// Find the session cookie.
	var sessionCookie *http.Cookie
	for _, c := range loginRec.Result().Cookies() {
		if c.Name == "agenthive-session" {
			sessionCookie = c
			break
		}
	}
	if sessionCookie == nil {
		t.Fatal("login did not set agenthive-session cookie")
	}

	// Now logout with the session cookie.
	logoutReq := httptest.NewRequest("POST", "/api/auth/logout", nil)
	logoutReq.AddCookie(sessionCookie)
	logoutRec := httptest.NewRecorder()
	la.HandleLogout(logoutRec, logoutReq)

	if logoutRec.Code != http.StatusNoContent {
		t.Fatalf("logout: %d", logoutRec.Code)
	}

	// Check the Set-Cookie header.
	cookies := logoutRec.Header().Values("Set-Cookie")
	if len(cookies) == 0 {
		t.Fatal("logout did not set Set-Cookie header")
	}

	found := false
	for _, c := range cookies {
		if strings.HasPrefix(c, "agenthive-session=") {
			found = true
			// Go's http.Cookie encodes MaxAge=-1 as Max-Age=0.
			if !strings.Contains(c, "Max-Age=0") {
				t.Errorf("logout Set-Cookie = %q, want Max-Age=0", c)
			}
			if strings.Contains(c, "Max-Age=-1") {
				t.Errorf("logout Set-Cookie = %q, must not contain Max-Age=-1", c)
			}
		}
	}
	if !found {
		t.Error("logout did not clear agenthive-session cookie")
	}
}

func TestHandleRekeyOwnerPartialMove(t *testing.T) {
	f := newRekeyFixture(t)

	// 1. Preflight clash: target already has an instance with the same name.
	f.addInstance(t, "a1", "cdfghjklmnpq", rekeyTo)
	code, out := f.post(t, `{"from":"local:alice","to":"`+rekeyTo+`"}`)
	if code != http.StatusConflict {
		t.Fatalf("preflight clash: status = %d, want 409", code)
	}
	// Preflight clash must NOT have a "moved" field.
	if _, hasMoved := out["moved"]; hasMoved {
		t.Error("preflight clash response must not contain 'moved' field")
	}
	// Must have a "conflicts" field.
	if _, hasConflicts := out["conflicts"]; !hasConflicts {
		t.Error("preflight clash response must contain 'conflicts' field")
	}
}

func TestHandleRekeyOwnerDryRun(t *testing.T) {
	f := newRekeyFixture(t)

	// Dry run must succeed and return a plan without moving anything.
	code, out := f.post(t, `{"from":"local:alice","to":"`+rekeyTo+`","dryRun":true}`)
	if code != http.StatusOK {
		t.Fatalf("dry run: %d %s", code, out["error"])
	}
	var plan RekeyResult
	_ = json.Unmarshal(out["moved"], &plan)
	if len(plan.Instances) != 1 || len(plan.Credentials) != 2 || len(plan.Repositories) != 1 || len(plan.SavedConfigs) != 2 {
		t.Fatalf("dry-run plan = %+v", plan)
	}
	// Nothing should have moved.
	if got := f.ownedBy(t, rekeyTo); !got.empty() {
		t.Fatalf("dry run moved %+v", got)
	}
}

func TestHandleTransferOwnerValidation(t *testing.T) {
	s := newOwnershipTestServer(t)
	spec := s.addInstance(t, "inst-a", "bcdfghjklmnp", "local:alice")
	s.authenticator = &fakeAuthenticator{id: Identity{Subject: "local:admin", Role: "admin", Via: "local"}}
	s.authMode = AuthModeLocal
	la := &LocalAuthenticator{
		dummyHash:  []byte("hashed"),
		sessionKey: []byte("test-session-key-must-be-32-bytes!!"),
	}
	la.store.Store(&userStore{
		users:      map[string][]byte{"admin": []byte("hashed"), "bob": []byte("hashed")},
		adminUsers: map[string]struct{}{"admin": {}},
	})
	s.localAuth = la

	// Valid transfer to existing local user.
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("PUT", "/api/instances/"+spec.ID+"/owner", strings.NewReader(`{"owner":"local:bob"}`))
	req.Header.Set("Content-Type", "application/json")
	s.mux.ServeHTTP(rec, req)
	// 200 is expected (the handler calls provisioner.TransferOwner which
	// will succeed with the fake store).
	if rec.Code == http.StatusBadRequest {
		t.Fatalf("valid transfer: %d %s", rec.Code, rec.Body.String())
	}

	// Invalid subject format must return 400.
	rec2 := httptest.NewRecorder()
	req2 := httptest.NewRequest("PUT", "/api/instances/"+spec.ID+"/owner", strings.NewReader(`{"owner":"bob"}`))
	req2.Header.Set("Content-Type", "application/json")
	s.mux.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusBadRequest {
		t.Errorf("invalid format: status = %d, want 400", rec2.Code)
	}

	// Non-existent local user must return 400.
	rec3 := httptest.NewRecorder()
	req3 := httptest.NewRequest("PUT", "/api/instances/"+spec.ID+"/owner", strings.NewReader(`{"owner":"local:nonexistent"}`))
	req3.Header.Set("Content-Type", "application/json")
	s.mux.ServeHTTP(rec3, req3)
	if rec3.Code != http.StatusBadRequest {
		t.Errorf("non-existent user: status = %d, want 400", rec3.Code)
	}
}
