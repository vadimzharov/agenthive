package apiserver

import "net/http"

var readOnlyAllowedPatterns = map[string]bool{
	"GET /test":                                       false,
	"POST /test":                                      false,
	"PUT /test":                                       false,
	"PATCH /test":                                     false,
	"DELETE /test":                                    false,
	"GET /api/other/":                                 false,
	"GET /docs":                                       true,
	"GET /docs/{path...}":                             true,
	"GET /healthz":                                    false,
	"GET /api/version":                                false,
	"GET /api/auth/me":                                true,
	"GET /api/auth/config":                            false,
	"POST /api/auth/login":                            false,
	"POST /api/auth/logout":                           false,
	"GET /api/auth/keys":                              true,
	"POST /api/auth/keys":                             false,
	"DELETE /api/auth/keys/{id}":                      false,
	"GET /api/settings/api-key-expiry":                false,
	"PUT /api/settings/api-key-expiry":                false,
	"GET /api/instances":                              true,
	"POST /api/instances":                             false,
	"POST /api/instances/check":                       false,
	"GET /api/instances/{id}":                         true,
	"GET /api/instances/{id}/tasks":                   true,
	"POST /api/instances/{id}/tasks":                  false,
	"GET /api/instances/{id}/tasks/{taskId}":          true,
	"GET /api/instances/{id}/tasks/{taskId}/output":   false,
	"GET /api/instances/{id}/tasks/{taskId}/logs":     false,
	"DELETE /api/instances/{id}/tasks/{taskId}":       false,
	"GET /api/instances/{id}/details":                 false,
	"PUT /api/instances/{id}":                         false,
	"POST /api/instances/{id}/check":                  false,
	"DELETE /api/instances/{id}":                      false,
	"PUT /api/instances/{id}/deletion-protection":     false,
	"POST /api/instances/{id}/restart":                false,
	"POST /api/instances/{id}/rerun":                  false,
	"POST /api/instances/{id}/workspace":              false,
	"GET /api/instances/{id}/workspace":               true,
	"DELETE /api/instances/{id}/workspace":            false,
	"GET /api/instances/{id}/workspace/shell":         false,
	"POST /api/instances/{id}/update":                 false,
	"POST /api/instances/{id}/stop":                   false,
	"POST /api/instances/{id}/start":                  false,
	"GET /api/instances/{id}/stop-preview":            true,
	"POST /api/instances/update-all":                  false,
	"GET /api/instances/{id}/terminal/":               false,
	"GET /api/instances/{id}/browser/":                false,
	"GET /api/instances/{id}/password":                false,
	"GET /api/instances/{id}/shell":                   false,
	"GET /api/instances/{id}/logs":                    false,
	"POST /api/instances/{id}/save-config":            false,
	"PUT /api/instances/{id}/owner":                   false,
	"GET /api/owners":                                 false,
	"POST /api/owners/rekey":                          false,
	"GET /api/saved-configs":                          true,
	"DELETE /api/saved-configs/{id}":                  false,
	"POST /api/saved-configs/{id}/edit-session":       false,
	"DELETE /api/saved-configs/{id}/edit-session":     false,
	"GET /api/saved-configs/{id}/edit-session/shell":  false,
	"POST /api/saved-configs/{id}/edit-session/save":  false,
	"GET /api/credentials":                            true,
	"POST /api/credentials":                           false,
	"PUT /api/credentials/{id}":                       false,
	"DELETE /api/credentials/{id}":                    false,
	"PUT /api/credentials/{id}/shared":                false,
	"GET /api/custom-skills":                          true,
	"POST /api/custom-skills":                         false,
	"GET /api/custom-skills/{name}":                   true,
	"PUT /api/custom-skills/{name}":                   false,
	"DELETE /api/custom-skills/{name}":                false,
	"GET /api/repositories":                           true,
	"POST /api/repositories":                          false,
	"PUT /api/repositories/{id}":                      false,
	"DELETE /api/repositories/{id}":                   false,
	"PUT /api/repositories/{id}/shared":               false,
	"GET /api/agent-defaults":                         true,
	"PUT /api/agent-defaults":                         false,
	"GET /api/agent-resource-defaults":                true,
	"PUT /api/agent-resource-defaults":                false,
	"GET /api/runtime-classes":                        true,
	"GET /api/settings/harness-tool-images":           true,
	"PUT /api/settings/harness-tool-images":           false,
	"GET /api/settings/harness-runtime-image":         false,
	"PUT /api/settings/harness-runtime-image":         false,
	"GET /api/settings/harness-capability-images":     false,
	"PUT /api/settings/harness-capability-images":     false,
	"GET /api/settings/harness-capability-resources":  false,
	"PUT /api/settings/harness-capability-resources":  false,
	"GET /api/settings/harness-capability-labels":     true,
	"PUT /api/settings/harness-capability-labels":     false,
	"GET /api/settings/harness-skills":                false,
	"PUT /api/settings/harness-skills":                false,
	"GET /api/settings/storage-class":                 false,
	"PUT /api/settings/storage-class":                 false,
	"GET /api/settings/domain":                        true,
	"PUT /api/settings/domain":                        false,
	"GET /api/settings/routing":                       false,
	"PUT /api/settings/routing":                       false,
	"GET /api/settings/k8s-sandbox":                   false,
	"PUT /api/settings/k8s-sandbox":                   false,
	"GET /api/settings/capability-namespace-defaults": false,
	"PUT /api/settings/capability-namespace-defaults": false,
	"GET /api/settings/buildkit":                      true,
	"PUT /api/settings/buildkit":                      false,
	"GET /api/settings/llm-endpoints":                 true,
	"PUT /api/settings/llm-endpoints":                 false,
	"GET /api/settings/litellm-endpoints":             true,
	"PUT /api/settings/litellm-endpoints":             false,
	"GET /api/settings/user-field-gating":             true,
	"PUT /api/settings/user-field-gating":             false,
	"GET /api/capabilities":                           true,
	"GET /api/capabilities/{id}":                      true,
	"PUT /api/capabilities/{id}":                      false,
	"POST /api/capabilities/{id}/validate":            false,
	"GET /api/capabilities/{id}/definition":           false,
	"POST /api/capabilities/{id}/reset":               false,
	"GET /api/capabilities/{id}/fleet-settings":       false,
	"PUT /api/capabilities/{id}/fleet-settings":       false,
	"GET /{path...}":                                  false,
}

// scopeEnforcement checks API key scope restrictions after the standard
// access-level authorization has passed. It is called from the middleware
// for requests authenticated via API key.
//
// "full" scope: same rights as the owner identity, no additional restriction.
// "read-only" scope: only safe GET reads are allowed. All mutating methods,
// WebSocket upgrades, and sensitive GET routes are denied.
func scopeEnforcement(r *http.Request, id Identity, allowed bool) bool {
	if id.Via != "api-key" || id.APIKeyScope != "read-only" {
		return true
	}
	return r.Method == http.MethodGet && allowed && !isWebSocketUpgrade(r)
}

// httpError is a simple error with an HTTP status code.
type httpError struct {
	status int
	msg    string
}

func (e *httpError) Error() string { return e.msg }

// scopeDeniedError is the error returned when a read-only key tries to
// access a denied route.
func scopeDeniedError() error {
	return &httpError{http.StatusForbidden, "API key has read-only scope"}
}
