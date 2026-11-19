// Package apiserver exposes instances.Provisioner over a small JSON REST
// API, plus serves the static admin UI (web/dist, a React+Vite build) at
// "/". No auth/session layer of its own -- see this repo's docs/security.md for why
// that's deliberately left to whatever sits in front of AgentHive (an
// authenticating ingress/oauth2-proxy/SSO), not reimplemented here.
package apiserver

import (
	"log"
	"net/http"
	"sync"

	"github.com/vadimzharov/agenthive/internal/credentials"
	"github.com/vadimzharov/agenthive/internal/instances"
	"github.com/vadimzharov/agenthive/internal/version"
)

type Server struct {
	provisioner   *instances.Provisioner
	creds         *credentials.Manager
	agentSettings *instances.AgentSettingsStore
	customSkills  *instances.CustomSkillManager
	webDir        string
	mux           *http.ServeMux

	// Cached webauth session cookies for each instance's browser
	// sidecar, keyed by instance name -- see browser.go.
	browserAuthMu sync.Mutex
	browserAuth   map[string]browserAuthEntry
}

func New(p *instances.Provisioner, creds *credentials.Manager, agentSettings *instances.AgentSettingsStore, customSkills *instances.CustomSkillManager, webDir string) *Server {
	s := &Server{provisioner: p, creds: creds, agentSettings: agentSettings, customSkills: customSkills, webDir: webDir, mux: http.NewServeMux(), browserAuth: map[string]browserAuthEntry{}}
	s.routes()
	return s
}

func (s *Server) Handler() http.Handler {
	return withLogging(s.mux)
}

func (s *Server) routes() {
	s.mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})

	// Which build is running -- lets anyone tell a release (v0.1.0) from
	// a dev image (sha-<shortsha>) on a given cluster without kubectl.
	s.mux.HandleFunc("GET /api/version", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"version": version.Version})
	})

	s.mux.HandleFunc("GET /api/instances", s.handleList)
	s.mux.HandleFunc("POST /api/instances", s.handleCreate)
	// Pre-flight only: the create-instance dialog calls this before
	// closing itself -- see handleCheckCreate's own doc comment.
	s.mux.HandleFunc("POST /api/instances/check", s.handleCheckCreate)
	s.mux.HandleFunc("GET /api/instances/{name}", s.handleGet)
	s.mux.HandleFunc("GET /api/instances/{name}/details", s.handleDetails)
	s.mux.HandleFunc("PUT /api/instances/{name}", s.handleUpdate)
	// Pre-flight for Edit: the edit dialog calls this before saving, so
	// hostname conflicts are shown before the dialog closes (issue #106).
	s.mux.HandleFunc("POST /api/instances/{name}/check", s.handleCheckUpdate)
	s.mux.HandleFunc("DELETE /api/instances/{name}", s.handleDelete)
	// Rolls the instance's pods to pick up Secret/ConfigMap changes an
	// edit made (the "Restart pending" badge) -- issue #48.
	s.mux.HandleFunc("POST /api/instances/{name}/restart", s.handleRestart)

	// Subtree pattern (trailing slash): matches this path and everything
	// below it (ttyd's token/ws/etc. requests) -- see terminal.go's doc
	// comment for why no path rewriting happens on ttyd's own side.
	s.mux.HandleFunc("GET /api/instances/{name}/terminal/", s.handleInstanceTerminal)
	// Same subtree convention as the terminal route above, for the
	// browser sidecar's web UI (noVNC + assets + its websockify
	// websocket, all path-relative) -- see browser.go for the webauth
	// login the proxy performs on the admin's behalf.
	s.mux.HandleFunc("GET /api/instances/{name}/browser/", s.handleInstanceBrowser)
	s.mux.HandleFunc("GET /api/instances/{name}/password", s.handleGetInstancePasswords)
	// Exact path, not a subtree like the terminal route above: this is
	// one logical WebSocket connection with no sub-resources of its own
	// (see shell.go).
	s.mux.HandleFunc("GET /api/instances/{name}/shell", s.handleInstanceShell)
	s.mux.HandleFunc("GET /api/instances/{name}/logs", s.handleInstanceLogs)
	// Save that running instance's config (login + session history) onto
	// AgentHive's own saved-configs PVC -- see instances.Provisioner.
	// SaveConfig and issue #3. Independent of Delete: an admin saves
	// explicitly, whenever, not as a delete-time checkbox.
	s.mux.HandleFunc("POST /api/instances/{name}/save-config", s.handleSaveConfig)

	s.mux.HandleFunc("GET /api/saved-configs", s.handleListSavedConfigs)
	s.mux.HandleFunc("DELETE /api/saved-configs/{name}", s.handleDeleteSavedConfig)
	// "Access files" on a saved config -- a terminal into a helper pod
	// holding its extracted files (configeditor.go, issue #25).
	s.mux.HandleFunc("POST /api/saved-configs/{name}/edit-session", s.handleStartEditSession)
	s.mux.HandleFunc("DELETE /api/saved-configs/{name}/edit-session", s.handleDiscardEditSession)
	s.mux.HandleFunc("GET /api/saved-configs/{name}/edit-session/shell", s.handleEditSessionShell)
	s.mux.HandleFunc("POST /api/saved-configs/{name}/edit-session/save", s.handleSaveEditSession)

	s.mux.HandleFunc("GET /api/credentials", s.handleListCredentials)
	s.mux.HandleFunc("POST /api/credentials", s.handleCreateCredential)
	s.mux.HandleFunc("DELETE /api/credentials/{name}", s.handleDeleteCredential)

	s.mux.HandleFunc("GET /api/custom-skills", s.handleListCustomSkills)
	s.mux.HandleFunc("POST /api/custom-skills", s.handleCreateCustomSkill)
	s.mux.HandleFunc("GET /api/custom-skills/{name}", s.handleGetCustomSkill)
	s.mux.HandleFunc("PUT /api/custom-skills/{name}", s.handleUpdateCustomSkill)
	s.mux.HandleFunc("DELETE /api/custom-skills/{name}", s.handleDeleteCustomSkill)

	s.mux.HandleFunc("GET /api/repositories", s.handleListRepositories)
	s.mux.HandleFunc("POST /api/repositories", s.handleCreateRepository)
	s.mux.HandleFunc("PUT /api/repositories/{id}", s.handleUpdateRepository)
	s.mux.HandleFunc("DELETE /api/repositories/{id}", s.handleDeleteRepository)

	s.mux.HandleFunc("GET /api/agent-defaults", s.handleGetAgentDefaults)
	s.mux.HandleFunc("PUT /api/agent-defaults", s.handleSetAgentDefaults)
	s.mux.HandleFunc("GET /api/agent-resource-defaults", s.handleGetAgentResourceDefaults)
	s.mux.HandleFunc("PUT /api/agent-resource-defaults", s.handleSetAgentResourceDefaults)

	// Read-only, no Settings-panel counterpart (unlike storage-class
	// below): RuntimeClassName is a per-instance, opt-in choice the
	// create/edit form offers directly, not a fleet-wide default.
	s.mux.HandleFunc("GET /api/runtime-classes", s.handleListRuntimeClasses)

	s.mux.HandleFunc("GET /api/settings/harness-tool-images", s.handleListHarnessToolImages)
	s.mux.HandleFunc("PUT /api/settings/harness-tool-images", s.handleSetHarnessToolImages)
	s.mux.HandleFunc("GET /api/settings/harness-runtime-image", s.handleGetHarnessRuntimeImage)
	s.mux.HandleFunc("PUT /api/settings/harness-runtime-image", s.handleSetHarnessRuntimeImage)
	s.mux.HandleFunc("GET /api/settings/harness-capability-images", s.handleGetHarnessCapabilityImages)
	s.mux.HandleFunc("PUT /api/settings/harness-capability-images", s.handleSetHarnessCapabilityImages)
	s.mux.HandleFunc("GET /api/settings/harness-capability-resources", s.handleGetHarnessCapabilityResources)
	s.mux.HandleFunc("PUT /api/settings/harness-capability-resources", s.handleSetHarnessCapabilityResources)
	s.mux.HandleFunc("GET /api/settings/harness-capability-labels", s.handleGetHarnessCapabilityLabels)
	s.mux.HandleFunc("PUT /api/settings/harness-capability-labels", s.handleSetHarnessCapabilityLabels)
	s.mux.HandleFunc("GET /api/settings/harness-skills", s.handleGetHarnessSkills)
	s.mux.HandleFunc("PUT /api/settings/harness-skills", s.handleSetHarnessSkills)

	s.mux.HandleFunc("GET /api/settings/storage-class", s.handleGetStorageClassSettings)
	s.mux.HandleFunc("PUT /api/settings/storage-class", s.handleSetStorageClassSettings)

	s.mux.HandleFunc("GET /api/settings/domain", s.handleGetDomainSettings)
	s.mux.HandleFunc("PUT /api/settings/domain", s.handleSetDomainSettings)

	s.mux.HandleFunc("GET /api/settings/routing", s.handleGetRoutingSettings)
	s.mux.HandleFunc("PUT /api/settings/routing", s.handleSetRoutingSettings)

	s.mux.HandleFunc("GET /api/settings/k8s-sandbox", s.handleGetK8sSandboxSettings)
	s.mux.HandleFunc("PUT /api/settings/k8s-sandbox", s.handleSetK8sSandboxSettings)

	s.mux.HandleFunc("GET /api/settings/llm-endpoints", s.handleGetLLMEndpoints)
	s.mux.HandleFunc("PUT /api/settings/llm-endpoints", s.handleSetLLMEndpoints)
	// Pre-issue-#5 names for the same two routes, kept so existing API
	// clients don't break.
	s.mux.HandleFunc("GET /api/settings/litellm-endpoints", s.handleGetLLMEndpoints)
	s.mux.HandleFunc("PUT /api/settings/litellm-endpoints", s.handleSetLLMEndpoints)

	// Static admin UI last, as the catch-all.
	s.mux.Handle("/", http.FileServer(http.Dir(s.webDir)))
}

func withLogging(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		log.Printf("%s %s", r.Method, r.URL.Path)
		next.ServeHTTP(w, r)
	})
}
