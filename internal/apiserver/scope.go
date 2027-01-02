package apiserver

import "net/http"

// readOnlySurfacesPatterns is a separate block for the extension surface
// proxy route, so its long key doesn't make gofmt realign the 400-line
// readOnlyAllowedPatterns map.
var readOnlySurfacesPatterns = map[string]bool{
	"GET /api/instances/{id}/surfaces/{capability}/{key}/": false,
}

// instanceAllowedPatterns is exhaustive: every registered pattern inherits
// an explicit deny unless it appears in the instance-key allowlist below.
var instanceAllowedPatterns = func() map[string]bool {
	m := make(map[string]bool, len(readOnlyAllowedPatterns)+len(readOnlySurfacesPatterns))
	for pattern := range readOnlyAllowedPatterns {
		m[pattern] = false
	}
	for pattern := range readOnlySurfacesPatterns {
		m[pattern] = false
	}
	for _, pattern := range []string{
		"GET /healthz", "GET /readyz", "GET /api/version", "GET /api/auth/config", "GET /api/auth/oidc/login", "GET /api/auth/oidc/callback", "GET /api/openapi.json", "GET /api/metrics/status", "GET /api/metrics/summary",
		"GET /docs", "GET /docs/{path...}", "GET /downloads/ah/{platform}", "GET /downloads/ah/SHA256SUMS", "GET /{path...}", "GET /api/auth/me",
		"GET /api/instances", "POST /api/instances", "POST /api/instances/check",
		"GET /api/instances/{id}", "GET /api/instances/{id}/metrics", "GET /api/instances/{id}/network", "DELETE /api/instances/{id}", "POST /api/instances/{id}/rerun",
		"GET /api/instances/{id}/handoff", "GET /api/instances/{id}/handoffs",
		"GET /api/instances/{id}/tasks", "POST /api/instances/{id}/tasks",
		"GET /api/instances/{id}/tasks/{taskId}", "GET /api/instances/{id}/tasks/{taskId}/output", "GET /api/instances/{id}/tasks/{taskId}/handoff",
		"GET /api/instances/{id}/tasks/{taskId}/logs", "DELETE /api/instances/{id}/tasks/{taskId}",
		"POST /api/agent/runs/{id}/ended",
		"POST /api/agent/questions", "POST /api/agent/questions/{id}/take", "GET /api/agent/peers", "POST /api/agent/peers/ask",
		"GET /api/instances/{id}/logs",
		"GET /api/credentials", "GET /api/repositories", "GET /api/templates", "GET /api/templates/{id}", "GET /api/custom-skills", "GET /api/saved-configs",
		"GET /api/capabilities", "GET /api/capabilities/{id}", "GET /api/agent-definitions", "GET /api/settings/llm-endpoints",
		"GET /api/settings/litellm-endpoints", "GET /api/agent-defaults", "GET /api/runtime-classes",
		"GET /api/settings/harness-tool-images", "GET /api/chat", "GET /api/chat/questions", "GET /api/chat/questions/{id}", "GET /api/settings/chat",
	} {
		m[pattern] = true
	}
	for _, pattern := range []string{"GET /api/chat", "GET /api/chat/questions", "GET /api/chat/questions/{id}", "DELETE /api/chat/questions/{id}", "POST /api/chat/questions/{id}/answer", "POST /api/chat/questions/{id}/redeliver", "GET /api/chat/channels", "POST /api/chat/channels/telegram/link", "DELETE /api/chat/channels/telegram", "GET /api/settings/chat", "PUT /api/settings/chat"} {
		m[pattern] = false
	}
	return m
}()

var readOnlyAllowedPatterns = map[string]bool{
	"POST /api/agent/runs/{id}/ended":         false,
	"POST /api/agent/questions":               false,
	"POST /api/agent/questions/{id}/take":     false,
	"GET /api/agent/peers":                    false,
	"POST /api/agent/peers/ask":               false,
	"GET /api/helper":                         false,
	"POST /api/helper/questions":              false,
	"GET /api/helper/questions/{id}":          false,
	"DELETE /api/helper/questions/{id}":       false,
	"GET /api/settings/helper":                false,
	"PUT /api/settings/helper":                false,
	"GET /api/egress-presets":                 true,
	"GET /api/egress-presets/{name}":          true,
	"POST /api/egress-presets":                false,
	"PUT /api/egress-presets/{name}":          false,
	"DELETE /api/egress-presets/{name}":       false,
	"POST /api/egress-presets/{name}/reset":   false,
	"POST /api/egress-presets/{name}/preview": false,
	"GET /test":                                           false,
	"POST /test":                                          false,
	"PUT /test":                                           false,
	"PATCH /test":                                         false,
	"DELETE /test":                                        false,
	"GET /api/other/":                                     false,
	"GET /docs":                                           true,
	"GET /docs/{path...}":                                 true,
	"GET /downloads/ah/{platform}":                        false,
	"GET /downloads/ah/SHA256SUMS":                        false,
	"GET /healthz":                                        false,
	"GET /readyz":                                         false,
	"GET /api/version":                                    false,
	"POST /api/backups":                                   false,
	"DELETE /api/chat/questions/{id}":                     false,
	"POST /api/chat/questions/{id}/answer":                false,
	"POST /api/chat/questions/{id}/redeliver":             false,
	"POST /api/chat/conversations/{id}/pause":             false,
	"POST /api/chat/conversations/{id}/continue":          false,
	"POST /api/chat/conversations/{id}/stop":              false,
	"PUT /api/settings/chat":                              false,
	"GET /api/backups/{id}/download":                      false,
	"GET /api/backups/options":                            true,
	"GET /api/openapi.json":                               true,
	"GET /api/auth/me":                                    true,
	"GET /api/auth/config":                                false,
	"GET /api/auth/oidc/login":                            false,
	"GET /api/surface-auth/start":                         false,
	"GET /api/auth/oidc/callback":                         false,
	"POST /api/auth/login":                                false,
	"POST /api/auth/logout":                               false,
	"GET /api/auth/keys":                                  true,
	"POST /api/auth/keys":                                 false,
	"DELETE /api/auth/keys/{id}":                          false,
	"GET /api/settings/api-key-expiry":                    true,
	"GET /api/settings/npm-registry":                      false,
	"PUT /api/settings/npm-registry":                      false,
	"PUT /api/settings/api-key-expiry":                    false,
	"GET /api/settings/internal-tls-status":               false,
	"POST /api/settings/internal-tls/rotate":              false,
	"POST /api/settings/internal-tls/retire":              false,
	"GET /api/metrics/status":                             true,
	"GET /api/metrics/summary":                            true,
	"GET /api/instances":                                  true,
	"POST /api/instances":                                 false,
	"POST /api/instances/check":                           false,
	"GET /api/instances/{id}":                             true,
	"GET /api/instances/{id}/network":                     true,
	"POST /api/instances/{id}/network/preview":            false,
	"GET /api/instances/{id}/metrics":                     true,
	"GET /api/instances/{id}/agenthive-access/key":        true,
	"POST /api/instances/{id}/agenthive-access/rotate":    false,
	"GET /api/instances/{id}/sessions":                    true,
	"POST /api/instances/{id}/sessions":                   false,
	"DELETE /api/instances/{id}/sessions/{name}":          false,
	"GET /api/instances/{id}/tasks":                       true,
	"POST /api/instances/{id}/tasks":                      false,
	"GET /api/instances/{id}/tasks/{taskId}":              true,
	"GET /api/instances/{id}/tasks/{taskId}/output":       false,
	"GET /api/instances/{id}/handoff":                     false,
	"GET /api/instances/{id}/handoffs":                    false,
	"GET /api/instances/{id}/tasks/{taskId}/handoff":      false,
	"GET /api/instances/{id}/tasks/{taskId}/logs":         false,
	"DELETE /api/instances/{id}/tasks/{taskId}":           false,
	"GET /api/instances/{id}/details":                     false,
	"POST /api/instances/{id}/save-as-template":           false,
	"PUT /api/instances/{id}":                             false,
	"POST /api/instances/{id}/check":                      false,
	"DELETE /api/instances/{id}":                          false,
	"PUT /api/instances/{id}/deletion-protection":         false,
	"POST /api/instances/{id}/restart":                    false,
	"POST /api/instances/{id}/buildkit/reset-cache":       false,
	"POST /api/instances/{id}/restart-process":            false,
	"POST /api/instances/{id}/rerun":                      false,
	"POST /api/instances/{id}/workspace":                  false,
	"POST /api/instances/{id}/files":                      false,
	"GET /api/instances/{id}/workspace":                   true,
	"DELETE /api/instances/{id}/workspace":                false,
	"GET /api/instances/{id}/workspace/shell":             false,
	"POST /api/instances/{id}/update":                     false,
	"POST /api/instances/{id}/stop":                       false,
	"POST /api/instances/{id}/start":                      false,
	"GET /api/instances/{id}/stop-preview":                true,
	"POST /api/instances/update-all":                      false,
	"POST /api/instances/move-toolbox-image":              false,
	"GET /api/instances/{id}/terminal/":                   false,
	"GET /api/instances/{id}/terminal-history":            false,
	"GET /api/instances/{id}/browser/":                    false,
	"GET /api/instances/{id}/password":                    false,
	"GET /api/instances/{id}/skills/outdated":             true,
	"GET /api/instances/{id}/shell":                       false,
	"GET /api/instances/{id}/logs":                        false,
	"POST /api/instances/{id}/save-config":                false,
	"POST /api/instances/{id}/backups":                    false,
	"GET /api/instance-backups/{token}":                   false,
	"POST /api/instance-restores/preview":                 false,
	"POST /api/instances/restore":                         false,
	"POST /api/instances/{id}/restore/preview":            false,
	"POST /api/instances/{id}/restore":                    false,
	"POST /api/restores":                                  false,
	"POST /api/restores/{id}/preview":                     false,
	"POST /api/restores/{id}/apply":                       false,
	"GET /api/restores/{id}":                              false,
	"GET /api/restores/current":                           false,
	"DELETE /api/restores/{id}":                           false,
	"GET /api/restore-status":                             true,
	"PUT /api/instances/{id}/owner":                       false,
	"GET /api/owners":                                     false,
	"GET /api/quota":                                      true,
	"POST /api/owners/rekey":                              false,
	"GET /api/saved-configs":                              true,
	"DELETE /api/saved-configs/{id}":                      false,
	"POST /api/saved-configs/{id}/edit-session":           false,
	"DELETE /api/saved-configs/{id}/edit-session":         false,
	"GET /api/saved-configs/{id}/edit-session/shell":      false,
	"POST /api/saved-configs/{id}/edit-session/save":      false,
	"GET /api/credentials":                                true,
	"POST /api/credentials":                               false,
	"PUT /api/credentials/{id}":                           false,
	"DELETE /api/credentials/{id}":                        false,
	"PUT /api/credentials/{id}/shared":                    false,
	"GET /api/custom-skills":                              true,
	"POST /api/custom-skills":                             false,
	"GET /api/custom-skills/{name}":                       true,
	"PUT /api/custom-skills/{name}":                       false,
	"DELETE /api/custom-skills/{name}":                    false,
	"GET /api/repositories":                               true,
	"POST /api/repositories":                              false,
	"PUT /api/repositories/{id}":                          false,
	"DELETE /api/repositories/{id}":                       false,
	"PUT /api/repositories/{id}/shared":                   false,
	"GET /api/templates":                                  true,
	"GET /api/teams":                                      true,
	"POST /api/teams":                                     false,
	"GET /api/teams/{id}":                                 true,
	"PUT /api/teams/{id}":                                 false,
	"DELETE /api/teams/{id}":                              false,
	"GET /api/teams/candidates":                           true,
	"POST /api/templates":                                 false,
	"GET /api/templates/{id}":                             true,
	"GET /api/webhooks":                                   true,
	"POST /api/webhooks":                                  false,
	"GET /api/webhooks/{id}":                              true,
	"PUT /api/webhooks/{id}":                              false,
	"DELETE /api/webhooks/{id}":                           false,
	"POST /api/webhooks/{id}/rotate-secret":               false,
	"POST /api/webhooks/{id}/test":                        false,
	"POST /api/webhooks/preview":                          false,
	"POST /hooks/{id}":                                    false,
	"PUT /api/templates/{id}":                             false,
	"DELETE /api/templates/{id}":                          false,
	"POST /api/templates/{id}/reset":                      false,
	"PUT /api/templates/{id}/hidden":                      false,
	"GET /api/agent-defaults":                             true,
	"PUT /api/agent-defaults":                             false,
	"GET /api/agent-resource-defaults":                    true,
	"PUT /api/agent-resource-defaults":                    false,
	"GET /api/agent-image-overrides":                      false,
	"PUT /api/agent-image-overrides/{definitionID}":       false,
	"DELETE /api/agent-image-overrides/{definitionID}":    false,
	"GET /api/storage-defaults":                           true,
	"PUT /api/storage-defaults":                           false,
	"GET /api/runtime-classes":                            true,
	"GET /api/settings/harness-tool-images":               true,
	"GET /api/chat":                                       true,
	"GET /api/chat/questions":                             true,
	"GET /api/chat/questions/{id}":                        true,
	"GET /api/chat/channels":                              true,
	"POST /api/chat/channels/telegram/link":               false,
	"DELETE /api/chat/channels/telegram":                  false,
	"GET /api/settings/chat":                              false,
	"GET /api/settings/chat/telegram":                     false,
	"PUT /api/settings/chat/telegram":                     false,
	"DELETE /api/settings/chat/telegram":                  false,
	"GET /api/settings/task-handoff":                      true,
	"PUT /api/settings/task-handoff":                      false,
	"PUT /api/settings/harness-tool-images":               false,
	"GET /api/settings/harness-runtime-image":             false,
	"PUT /api/settings/harness-runtime-image":             false,
	"GET /api/settings/storage-class":                     false,
	"PUT /api/settings/storage-class":                     false,
	"GET /api/settings/domain":                            true,
	"PUT /api/settings/domain":                            false,
	"GET /api/settings/node-scheduling":                   true,
	"GET /api/settings/custom-pod-labels":                 true,
	"PUT /api/settings/custom-pod-labels":                 false,
	"GET /api/settings/agent-egress":                      true,
	"POST /api/egress-proxy/check":                        false,
	"GET /api/settings/sandbox-permission-sets":           true,
	"POST /api/settings/sandbox-permission-sets":          false,
	"PUT /api/settings/sandbox-permission-sets/{name}":    false,
	"DELETE /api/settings/sandbox-permission-sets/{name}": false,
	"PUT /api/settings/node-scheduling":                   false,
	"GET /api/settings/routing":                           false,
	"PUT /api/settings/routing":                           false,
	"GET /api/settings/network-policy":                    false,
	"PUT /api/settings/network-policy":                    false,
	"PUT /api/settings/network":                           false,
	"GET /api/settings/agent-quota":                       false,
	"PUT /api/settings/agent-quota":                       false,
	"POST /api/settings/network-policy/preview":           false,
	"GET /api/settings/capability-namespace-defaults":     false,
	"PUT /api/settings/capability-namespace-defaults":     false,
	"GET /api/settings/llm-endpoints":                     true,
	"PUT /api/settings/llm-endpoints":                     false,
	"GET /api/settings/litellm-endpoints":                 true,
	"PUT /api/settings/litellm-endpoints":                 false,
	"GET /api/settings/user-field-gating":                 true,
	"PUT /api/settings/user-field-gating":                 false,
	"GET /api/capabilities":                               true,
	"GET /api/agent-definitions":                          true,
	"GET /api/agent-definitions/admin":                    false,
	"POST /api/agent-definitions":                         false,
	"GET /api/agent-definitions/{id}":                     false,
	"PUT /api/agent-definitions/{id}":                     false,
	"DELETE /api/agent-definitions/{id}":                  false,
	"POST /api/agent-definitions/{id}/reset":              false,
	"POST /api/agent-definitions/validate":                false,
	"GET /api/capabilities/{id}":                          true,
	"PUT /api/capabilities/{id}":                          false,
	"POST /api/capabilities/{id}/validate":                false,
	"GET /api/capabilities/{id}/definition":               false,
	"POST /api/capabilities/{id}/reset":                   false,
	"PUT /api/capabilities/{id}/skill":                    false,
	"DELETE /api/capabilities/{id}/skill":                 false,
	"GET /api/capabilities/{id}/fleet-settings":           false,
	"PUT /api/capabilities/{id}/fleet-settings":           false,
	"GET /api/capabilities/buildkit/isolation":            true,
	// Recipe reads remain admin-only for read-only keys because recipes
	// expose fleet build configuration and private registry repository names.
	"GET /api/images/recipes":                     false,
	"POST /api/images/recipes":                    false,
	"GET /api/images/recipes/{name}":              false,
	"PUT /api/images/recipes/{name}":              false,
	"DELETE /api/images/recipes/{name}":           false,
	"POST /api/images/recipes/{name}/reset":       false,
	"POST /api/images/recipes/{name}/build":       false,
	"GET /api/images/builds":                      false,
	"GET /api/images/builds/{id}":                 false,
	"GET /api/images/builds/{id}/logs":            false,
	"POST /api/images/builds/{id}/cancel":         false,
	"GET /api/settings/image-build-target":        false,
	"GET /api/chat/threads":                       true,
	"GET /api/chat/conversations/{id}":            true,
	"GET /api/chat/runs/{id}/output":              false,
	"POST /api/chat/conversations":                false,
	"DELETE /api/chat/conversations/{id}":         false,
	"POST /api/chat/conversations/{id}/messages":  false,
	"DELETE /api/chat/messages/{id}":              false,
	"POST /api/chat/messages/{id}/resend":         false,
	"POST /api/chat/runs/{id}/stop":               false,
	"PUT /api/settings/image-build-target":        false,
	"POST /api/settings/image-build-target/check": false,
	"GET /{path...}":                              false,
}

// chatKeyAllowedPatterns is the complete surface available to an instance
// key issued for chat alone. Keep this explicit: instance keys normally have
// access to the child-agent API, which a chat key must never inherit.
var chatKeyAllowedPatterns = map[string]bool{
	"GET /api/version":                    true,
	"GET /api/auth/me":                    true,
	"POST /api/agent/runs/{id}/ended":     true,
	"POST /api/agent/questions":           true,
	"POST /api/agent/questions/{id}/take": true,
	"GET /api/agent/peers":                true,
	"POST /api/agent/peers/ask":           true,
}

func instanceKeyRouteAllowed(pattern string, resolved InstanceKeyResolution) bool {
	if !resolved.Enabled || !resolved.Exists {
		return false
	}
	// Chat endpoints are a separate capability boundary. An access key keeps
	// its normal routes, but only agents with Chat may submit or take questions.
	if pattern == "POST /api/agent/questions" || pattern == "POST /api/agent/questions/{id}/take" || pattern == "GET /api/agent/peers" || pattern == "POST /api/agent/peers/ask" {
		return resolved.HasChat
	}
	if resolved.HasChat && !resolved.HasAccess {
		return chatKeyAllowedPatterns[pattern]
	}
	return true
}

func init() {
	for k, v := range readOnlySurfacesPatterns {
		readOnlyAllowedPatterns[k] = v
	}
}

// scopeEnforcement checks API key scope restrictions after the standard
// access-level authorization has passed. It is called from the middleware
// for requests authenticated via API key.
//
// "full" scope: same rights as the owner identity, no additional restriction.
// "read-only" scope: only safe GET reads are allowed. All mutating methods,
// WebSocket upgrades, and sensitive GET routes are denied.
func scopeEnforcement(r *http.Request, id Identity, allowed bool, instanceAllowed ...bool) bool {
	if id.Via != "api-key" {
		return true
	}
	if id.APIKeyScope == "instance" {
		// The route's explicit instance-key allowlist controls which reads and
		// writes this scoped key may perform. Route registration includes the
		// method, and ownership checks in the handler constrain the target.
		return len(instanceAllowed) > 0 && instanceAllowed[0] && !isWebSocketUpgrade(r)
	}
	if id.APIKeyScope != "read-only" {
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
