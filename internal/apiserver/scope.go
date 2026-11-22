package apiserver

import (
	"net/http"
	"strings"
)

// scopeEnforcement checks API key scope restrictions after the standard
// access-level authorization has passed. It is called from the middleware
// for requests authenticated via API key.
//
// "full" scope: same rights as the owner identity, no additional restriction.
// "read-only" scope: only safe GET reads are allowed. All mutating methods,
// WebSocket upgrades, and sensitive GET routes are denied.
func scopeEnforcement(r *http.Request, id Identity, pattern string) bool {
	if id.Via != "api-key" || id.APIKeyScope != "read-only" {
		return true
	}

	// Deny all mutating methods.
	if r.Method != http.MethodGet {
		return false
	}

	// Deny WebSocket upgrades.
	if isWebSocketUpgrade(r) {
		return false
	}

	// Deny sensitive GET routes.
	if isReadOnlyDeniedPath(r.URL.Path, pattern) {
		return false
	}

	return true
}

// isReadOnlyDeniedPath returns true if the path or pattern is in the
// read-only deny list (terminal, browser, password, shell, logs, details,
// edit-session shell).
func isReadOnlyDeniedPath(path, pattern string) bool {
	// Terminal subtree
	if strings.Contains(path, "/terminal/") {
		return true
	}
	// Browser subtree
	if strings.Contains(path, "/browser/") {
		return true
	}
	// Sensitive endpoints (check path segments, not substring match, to avoid
	// false positives on instance names that happen to contain these words)
	parts := strings.Split(strings.Trim(path, "/"), "/")
	for i := 0; i < len(parts); i++ {
		if parts[i] == "password" || parts[i] == "shell" || parts[i] == "logs" {
			return true
		}
		if parts[i] == "details" && i > 0 && parts[i-1] != "" {
			// /api/instances/{id}/details
			return true
		}
	}
	// Edit-session shell
	if strings.Contains(path, "/edit-session/shell") {
		return true
	}

	// Also check the pattern for subtree routes
	if pattern == "GET /api/instances/{id}/terminal/" ||
		pattern == "GET /api/instances/{id}/browser/" {
		return true
	}

	return false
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
