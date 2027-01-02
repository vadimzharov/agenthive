// Package apiserver exposes instances.Provisioner over a small JSON REST
// API, plus serves the static admin UI (web/dist, a React+Vite build) at
// "/". Authentication and authorization are now handled through the auth
// layer (see auth.go, route.go).
package apiserver

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/vadimzharov/agenthive/api/openapi"
	v1alpha1 "github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/ahcliversion"
	"github.com/vadimzharov/agenthive/internal/apikeys"
	"github.com/vadimzharov/agenthive/internal/chatapi"
	"github.com/vadimzharov/agenthive/internal/credentials"
	"github.com/vadimzharov/agenthive/internal/imagebuilds"
	"github.com/vadimzharov/agenthive/internal/instances"
	"github.com/vadimzharov/agenthive/internal/metrics"
	"github.com/vadimzharov/agenthive/internal/teams"
	"github.com/vadimzharov/agenthive/internal/version"
	"gopkg.in/yaml.v3"
	"k8s.io/client-go/kubernetes"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

type Server struct {
	chatEnabled       bool
	egressProxyClient kubernetes.Interface
	egressProxyNS     string
	egressProxyLookup proxyTargetLookup
	telegramSecrets   kubernetes.Interface
	telegramNamespace string

	runEndedMu               sync.Mutex
	runEnded                 map[string]*runEndedNudgeState
	provisioner              *instances.Provisioner
	chat                     chatapi.Service
	teams                    chatapi.TeamService
	teamLookup               AgentTeamLookup
	conversations            chatapi.ConversationService
	webhookTaskStarter       webhookTaskStarter
	sessionCommandExecutor   sessionCommandExecutor
	uploadFile               instanceFileUploader
	creds                    *credentials.Manager
	agentSettings            *instances.AgentSettingsStore
	imageRecipes             *imagebuilds.Store
	imageBuilds              *imagebuilds.Service
	customSkills             *instances.CustomSkillManager
	teamStore                *teams.Store
	metrics                  *metrics.Service
	backupTokens             *backupTokenStore
	controlPlaneBackupTokens *controlPlaneBackupTokenStore
	backupTransfers          *backupTransferStore
	restoreTransfers         *restoreTransferStore
	restoreOnce              sync.Once
	helperMu                 sync.Mutex
	helperDocsPagesOnce      sync.Once
	helperDocsPages          []helperDocPage
	docsPagesOnce            sync.Once
	docsPages                map[string]struct{}
	restores                 *restoreAPIState
	webDir                   string
	docsDir                  string
	cliDir                   string
	cliSumsMu                sync.Mutex
	cliSums                  string
	docsDirWarn              sync.Once
	mux                      *http.ServeMux
	webhookMux               *http.ServeMux
	surfaceMux               *http.ServeMux
	webhookPublicHost        string
	publicURLHost            string
	publicURL                string
	surfaceHostCacheMu       sync.Mutex
	surfaceHostCacheAt       time.Time
	surfaceHostCache         map[string]surfaceHostCacheEntry
	surfaceRouteReconcileMu  sync.Mutex
	surfaceCodesMu           sync.Mutex
	surfaceCodes             map[string]surfaceCodeClaims
	// capabilityClient is the controller-runtime client used to list
	// AgentCapability CRs for the catalog. Nil if not set (pre-#325).
	capabilityClient    capabilityClient
	definitionClient    client.Client
	templateClient      client.Client
	definitionNS        string
	definitionsReady    atomic.Bool
	definitionsReadySet atomic.Bool

	// Auth layer
	authMode      AuthMode
	authenticator Authenticator
	auditLogger   *AuditLogger
	routeEntries  []routeEntry

	// Local auth (auth.mode=local)
	localAuth *LocalAuthenticator

	// Proxy auth (auth.mode=proxy)
	proxyAuth Authenticator

	// OIDC auth (auth.mode=oidc)
	oidcAuth *OIDCAuthenticator

	// API keys (authenticated modes only, nil in none mode)
	apiKeyStore          *apikeys.Store
	instanceKeyResolver  InstanceKeyResolver
	apiKeyAuthMode       AuthMode // auth mode at time of SetAPIKeyAuth (for cross-mode detection)
	apiKeyProxyTrust     string   // proxy trust type at time of SetAPIKeyAuth
	apiKeyProxyIssuer    string   // proxy issuer at time of SetAPIKeyAuth
	configuredAdminUsers []string

	// Subjects seen signing in (issue #275); nil records nothing.
	knownUsers *KnownUsers

	// Proxy token signing key (32 random bytes), persisted in the
	// agenthive-proxy-token-key Secret so tokens survive restarts.
	// Used to sign tokens for the sandboxed terminal and browser
	// proxy iframes.
	proxyTokenKey            []byte
	proxyAccessCheckInterval time.Duration
	proxyAccessCheckTimeout  time.Duration
	proxyAccessMonitorWG     sync.WaitGroup
	openAPISpecJSON          string
	internalTLSStatus        func(context.Context) map[string]interface{}
	internalTLSRotate        func(context.Context) (map[string]interface{}, string, error)
	internalTLSRetire        func(context.Context) (map[string]interface{}, string, error)

	// Cached webauth session cookies for each instance's browser
	// sidecar, keyed by instance name -- see browser.go.
	browserAuthMu          sync.Mutex
	browserAuth            map[string]browserAuthEntry
	sessionsLocksMu        sync.Mutex
	webhookLocksMu         sync.Mutex
	webhookLocks           map[string]*sync.Mutex
	webhookStatusReader    client.Reader
	webhookRecentMu        sync.Mutex
	webhookRecent          map[string]webhookRecentDeliveries
	webhookCoalesceMu      sync.Mutex
	webhookPendingAuth     map[string]int64
	webhookPendingIgnored  map[string][]v1alpha1.AgentWebhookIgnoredDelivery
	webhookLastStatusWrite map[string]time.Time
	webhookFlushScheduled  map[string]bool
	sessionsLocks          map[string]*sync.Mutex
	readWaits              waitLimiter
	instanceWaitHub        instanceWaitHub
}

// SetEgressProxyStatusClient configures reads of the optional proxy Deployment.
func (s *Server) SetEgressProxyStatusClient(k kubernetes.Interface, namespace string) {
	s.egressProxyClient, s.egressProxyNS = k, namespace
}

var openAPISpecOnce sync.Once
var cachedOpenAPISpecJSON []byte
var cachedOpenAPISpecErr error

func New(p *instances.Provisioner, creds *credentials.Manager, agentSettings *instances.AgentSettingsStore, imageRecipes *imagebuilds.Store, customSkills *instances.CustomSkillManager, webDir string, proxyTokenKey []byte, docsDir ...string) (*Server, error) {
	docsRoot := "docs-site"
	if len(docsDir) > 0 && docsDir[0] != "" {
		docsRoot = docsDir[0]
	}
	openAPISpecOnce.Do(func() {
		cachedOpenAPISpecJSON, cachedOpenAPISpecErr = openAPISpecJSON()
	})
	if cachedOpenAPISpecErr != nil {
		return nil, fmt.Errorf("precomputing embedded OpenAPI JSON: %w", cachedOpenAPISpecErr)
	}
	s := &Server{
		backupTokens:             newBackupTokenStore(),
		controlPlaneBackupTokens: newControlPlaneBackupTokenStore(),
		backupTransfers:          newBackupTransferStore(),
		restoreTransfers:         newRestoreTransferStore(),
		provisioner:              p,
		creds:                    creds,
		agentSettings:            agentSettings,
		imageRecipes:             imageRecipes,
		imageBuilds:              imagebuilds.NewService(p.KubernetesClient(), imageRecipes.Namespace()),
		customSkills:             customSkills,
		webDir:                   webDir,
		docsDir:                  docsRoot,
		cliDir:                   cliDirectory(),
		mux:                      http.NewServeMux(),
		surfaceMux:               http.NewServeMux(),
		surfaceCodes:             map[string]surfaceCodeClaims{},
		authMode:                 AuthModeNone,
		authenticator:            &NoneAuthenticator{},
		auditLogger:              NewAuditLogger(os.Stdout),
		proxyTokenKey:            proxyTokenKey,
		openAPISpecJSON:          string(cachedOpenAPISpecJSON),
		browserAuth:              map[string]browserAuthEntry{},
	}
	p.SetInstanceChangeNotifier(s.instanceWaitHub.notify)
	p.SetBeforeRenderHook(func(ctx context.Context, spec instances.StoredSpec) error {
		return s.reconcileSurfaceRoutesForApply(ctx, spec)
	})
	p.SetAfterRenderHook(func(ctx context.Context, spec instances.StoredSpec) error {
		return s.reconcileSurfaceRoutesForApply(ctx, spec)
	})
	s.routes()
	s.maintainRestoreUploads()
	s.definitionsReady.Store(true)
	return s, nil
}

// SetChatEnabled records chart configuration even when the service is unreachable.
func (s *Server) SetChatEnabled(enabled bool) {
	s.chatEnabled = enabled
	if s.provisioner != nil {
		s.provisioner.SetChatEnabled(enabled)
	}
}

// SetTelegramSecretClient configures the namespaced write-only bot token store.
func (s *Server) SetTelegramSecretClient(k kubernetes.Interface, namespace string) {
	s.telegramSecrets, s.telegramNamespace = k, namespace
}

func (s *Server) SetKnownUsers(k *KnownUsers) {
	s.knownUsers = k
}

// SetChat enables the optional chat service and its leader-only delivery loop.
func (s *Server) SetChat(service chatapi.Service) {
	s.chat = service
	s.conversations = nil
	if conversations, ok := service.(chatapi.ConversationService); ok {
		s.conversations = conversations
	}
	if service != nil {
		s.chatEnabled = true
	}
}

// AgentTeamLookup reads the team that currently contains an agent. It is
// deliberately small so the Kubernetes-backed team store can be wired here.
type AgentTeamLookup interface {
	ForAgent(context.Context, string) (*v1alpha1.Team, error)
}

// SetAgentTeams configures teammate lookup and the chat service operations
// used by the agent-only team API.
func (s *Server) SetAgentTeams(lookup AgentTeamLookup, service chatapi.TeamService) {
	s.teamLookup, s.teams = lookup, service
}

// RunChatDeliveries runs the delivery worker for the elected API replica.
func (s *Server) RunChatDeliveries(ctx context.Context) {
	instances.RunChatDeliveries(ctx, s.chat, s)
}

func (s *Server) ImageBuildService() *imagebuilds.Service { return s.imageBuilds }

// SetMetricsService enables the optional metrics API.
func (s *Server) SetMetricsService(m *metrics.Service) { s.metrics = m }

func (s *Server) SetAuthMode(mode AuthMode) {
	s.authMode = mode
	switch mode {
	case AuthModeNone:
		s.authenticator = &NoneAuthenticator{}
	default:
		// Other modes not yet implemented.
		s.authenticator = &NoneAuthenticator{}
	}
}

// AuditLogger returns the server's audit logger.
func (s *Server) AuditLogger() *AuditLogger {
	return s.auditLogger
}

// SetCapabilityClient sets the controller-runtime client used to list
// AgentCapability CRs for the catalog. Only needed for extension capabilities
// from AgentCapability objects (#325).
func (s *Server) SetCapabilityClient(cc capabilityClient) {
	s.capabilityClient = cc
}

// SetDefinitionClient sets the reader used by the signed-in agent catalog.
func (s *Server) SetDefinitionClient(c client.Client, namespace ...string) {
	s.definitionClient = c
	if len(namespace) > 0 {
		s.definitionNS = namespace[0]
	}
}

// SetTemplateClient configures the namespaced AgentTemplate store.
func (s *Server) SetTemplateClient(c client.Client, namespace string) {
	s.templateClient, s.definitionNS = c, namespace
	s.webhookStatusReader = c
}

// SetTeamsClient configures team persistence with an uncached membership reader.
func (s *Server) SetTeamsClient(writer client.Client, reader client.Reader, namespace string) *teams.Store {
	s.teamStore = teams.NewStoreWithReader(writer, reader, namespace)
	s.definitionNS = namespace
	return s.teamStore
}

// SetWebhookStatusReader configures an uncached reader for webhook status.
func (s *Server) SetWebhookStatusReader(r client.Reader) { s.webhookStatusReader = r }

// capabilityClient is the subset of controller-runtime client.Client needed
// for listing AgentCapability objects.
type capabilityClient interface {
	client.Client
}

type combinedRoleResolver struct {
	local *LocalAuthenticator
	oidc  *OIDCAuthenticator
}

type sessionTypeAuthenticator struct {
	local *LocalAuthenticator
	oidc  *OIDCAuthenticator
}

func (a sessionTypeAuthenticator) Auth(r *http.Request) (Identity, error) {
	cookie, err := r.Cookie("agenthive-session")
	if err != nil {
		return Identity{}, ErrNotApplicable
	}
	switch sessionType(cookie.Value, a.oidc.sessionKey) {
	case "local":
		if a.local == nil {
			return Identity{}, errors.New("local sign-in is disabled")
		}
		return a.local.Auth(r)
	case "oidc":
		return a.oidc.Auth(r)
	default:
		return Identity{}, errors.New("invalid session cookie")
	}
}

func (r combinedRoleResolver) RoleForSubject(subject string) (string, bool) {
	if strings.HasPrefix(subject, "local:") {
		return r.local.RoleForSubject(subject)
	}
	return r.oidc.RoleForSubject(subject)
}

// SetLocalAuth sets the LocalAuthenticator for auth.mode=local.
func (s *Server) SetLocalAuth(la *LocalAuthenticator) {
	s.localAuth = la
	la.SetRemovedUserHandler(func(username string) {
		if channels, ok := s.chat.(chatapi.ChannelService); ok {
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()
				_, err := channels.UnlinkOwner(ctx, chatapi.ChannelTelegram, "local:"+username)
				if err != nil && !errors.Is(err, chatapi.ErrNotFound) {
					log.Printf("Telegram account unlink after local user removal failed")
				}
			}()
		}
	})
	s.authMode = AuthModeLocal
	s.authenticator = la
}

// SetProxyAuth sets the proxy authenticator for auth.mode=proxy.
func (s *Server) SetProxyAuth(pa Authenticator) {
	s.proxyAuth = pa
	s.authMode = AuthModeProxy
	s.authenticator = pa
}

func (s *Server) SetOIDCAuth(oa *OIDCAuthenticator) {
	oa.SetAuditLogger(s.auditLogger)
	s.oidcAuth = oa
	s.authMode = AuthModeOIDC
	s.authenticator = oa
}

// SetAPIKeyAuth wires the API key authenticator into the server.
// It wraps the existing authenticator with an AuthenticatorChain that
// tries the API key authenticator first, then falls back to the mode
// authenticator (local/proxy/OIDC). Only called for authenticated modes.
func (s *Server) SetAPIKeyAuth(store *apikeys.Store, adminUsers []string) {
	s.configuredAdminUsers = append([]string(nil), adminUsers...)
	s.apiKeyStore = store
	s.apiKeyAuthMode = s.authMode
	if s.authMode == AuthModeOIDC && s.oidcAuth != nil {
		s.apiKeyProxyTrust = "jwt"
		s.apiKeyProxyIssuer = s.oidcAuth.config.IssuerURL
	}
	if s.authMode == AuthModeProxy {
		if jwt, ok := s.proxyAuth.(*JWTAuthenticator); ok {
			s.apiKeyProxyTrust = "jwt"
			s.apiKeyProxyIssuer = jwt.issuer
		} else if _, ok := s.proxyAuth.(*SharedSecretAuthenticator); ok {
			s.apiKeyProxyTrust = "sharedSecret"
		}
	}
	// Build the chain: API key first, then the existing mode authenticator.
	var roleResolver subjectRoleResolver
	if s.localAuth != nil && s.oidcAuth != nil {
		roleResolver = combinedRoleResolver{local: s.localAuth, oidc: s.oidcAuth}
	} else if s.localAuth != nil {
		roleResolver = s.localAuth
	} else if s.oidcAuth != nil {
		roleResolver = s.oidcAuth
	}
	keyAuth := NewAPIKeyAuthenticator(store, roleResolver, adminUsers)
	keyAuth.SetInstanceResolver(provisionerInstanceKeyResolver{s.provisioner})
	s.instanceKeyResolver = provisionerInstanceKeyResolver{s.provisioner}
	keyAuth.SetAuthMode(s.authMode)
	if s.localAuth != nil && s.oidcAuth != nil {
		keyAuth.SetLocalAndOIDC(true)
	}
	// Pass proxy trust type and issuer for cross-mode key validation.
	if s.authMode == AuthModeOIDC && s.oidcAuth != nil {
		keyAuth.SetProxyConfig("jwt", s.oidcAuth.config.IssuerURL)
	}
	if s.authMode == AuthModeProxy {
		if jwt, ok := s.proxyAuth.(*JWTAuthenticator); ok {
			keyAuth.SetProxyConfig("jwt", jwt.issuer)
		} else if _, ok := s.proxyAuth.(*SharedSecretAuthenticator); ok {
			keyAuth.SetProxyConfig("sharedSecret", "")
		}
	}
	baseAuthenticator := s.authenticator
	if s.localAuth != nil && s.oidcAuth != nil {
		baseAuthenticator = sessionTypeAuthenticator{local: s.localAuth, oidc: s.oidcAuth}
	}
	s.authenticator = &AuthenticatorChain{
		authenticators: []Authenticator{keyAuth, baseAuthenticator},
	}
}

func (s *Server) Handler() http.Handler {
	return withLogging(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/internal/transfers/") {
			http.NotFound(w, r)
			return
		}
		s.mux.ServeHTTP(w, r)
	}))
}

// InternalTLSHandler exposes transfer uploads only on the private TLS
// listener. The public listener continues to use Handler().
func (s *Server) InternalTLSHandler() http.Handler {
	return withLogging(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/internal/transfers/") {
			s.handleTransfer(w, r)
			return
		}
		s.mux.ServeHTTP(w, r)
	}))
}

// WebhookHandler exposes only the signed webhook receiver for a dedicated listener.
func (s *Server) WebhookHandler() http.Handler {
	if s.webhookMux == nil {
		return http.NotFoundHandler()
	}
	return withLogging(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeError(w, http.StatusNotFound, errors.New("not found"))
			return
		}
		s.webhookMux.ServeHTTP(w, r)
	}))
}

// SurfaceHandler exposes only the dedicated agent-host listener. The API and
// static UI mux are intentionally not reachable through this handler.
func (s *Server) SurfaceHandler() http.Handler {
	return withLogging(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		if (r.URL.Path == "/.agenthive" || strings.HasPrefix(r.URL.Path, "/.agenthive/")) && r.URL.Path != "/.agenthive/callback" {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		if _, ok, err := s.surfaceTargetForHost(r.Context(), r.Host); err != nil {
			http.Error(w, "surface lookup unavailable", http.StatusServiceUnavailable)
			return
		} else if !ok {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		if r.URL.Path == "/.agenthive/callback" {
			s.handleSurfaceCallback(w, r)
			return
		}
		s.handleSurfaceRequest(w, r)
	}))
}

// SetWebhookPublicHost configures the externally reachable HTTPS hostname.
func (s *Server) SetWebhookPublicHost(host string) {
	s.webhookPublicHost = strings.TrimSpace(host)
	if s.provisioner != nil {
		s.provisioner.SetSurfacePublicHosts(s.publicURLHost, s.webhookPublicHost)
	}
}

// SetSurfacePublicURL configures AgentHive's public origin for host-conflict
// checks and sign-in redirects.
func (s *Server) SetSurfacePublicURL(raw string) {
	if parsed, err := url.Parse(strings.TrimSpace(raw)); err == nil && parsed.IsAbs() && strings.EqualFold(parsed.Scheme, "https") && parsed.Host != "" {
		s.publicURLHost = parsed.Host
		s.publicURL = strings.TrimRight(parsed.Scheme+"://"+parsed.Host, "/")
	}
	if s.provisioner != nil {
		s.provisioner.SetSurfacePublicHosts(s.publicURLHost, s.webhookPublicHost)
	}
}

// SetAgentDefinitionsReady gates API traffic until the initial built-in seed pass completes.
func (s *Server) SetAgentDefinitionsReady(ready bool) {
	s.definitionsReady.Store(ready)
	s.definitionsReadySet.Store(true)
}

func (s *Server) routes() {
	s.route("GET /api/surface-auth/start", public, s.handleSurfaceAuthStart)
	s.route("GET /healthz", public, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})
	s.route("GET /readyz", public, func(w http.ResponseWriter, r *http.Request) {
		if s.definitionsReadySet.Load() && !s.definitionsReady.Load() {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "starting: agent definitions not loaded yet"})
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})

	// Which build is running -- lets anyone tell a release (v0.1.0) from
	// a dev image (sha-<shortsha>) on a given cluster without kubectl.
	s.route("GET /api/version", public, func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]interface{}{"version": version.Version, "cliVersion": ahcliversion.Version, "maxUploadBytes": maxUploadBytes})
	})

	s.route("GET /downloads/ah/{platform}", public, s.handleAHDownload)
	s.route("GET /downloads/ah/SHA256SUMS", public, s.handleAHSums)

	// Auth identity endpoint (issue #223)
	s.route("GET /api/auth/me", user, s.handleAuthMe)
	s.route("GET /api/chat", userFiltered, s.handleChatStatus)
	s.route("GET /api/chat/threads", userFiltered, s.handleChatThreads)
	s.route("POST /api/chat/conversations", userFiltered, s.handleChatCreateConversation)
	s.route("GET /api/chat/conversations/{id}", userFiltered, s.handleChatGetConversation)
	s.route("DELETE /api/chat/conversations/{id}", userFiltered, s.handleChatDeleteConversation)
	s.route("POST /api/chat/conversations/{id}/messages", userFiltered, s.handleChatSendMessage)
	s.route("POST /api/chat/conversations/{id}/pause", userFiltered, s.handleChatPauseConversation)
	s.route("POST /api/chat/conversations/{id}/continue", userFiltered, s.handleChatContinueConversation)
	s.route("POST /api/chat/conversations/{id}/stop", userFiltered, s.handleChatStopConversation)
	s.route("DELETE /api/chat/messages/{id}", userFiltered, s.handleChatCancelMessage)
	s.route("POST /api/chat/messages/{id}/resend", userFiltered, s.handleChatResendMessage)
	s.routeSensitive("GET /api/chat/runs/{id}/output", userFiltered, s.handleChatRunOutput)
	s.route("POST /api/chat/runs/{id}/stop", userFiltered, s.handleChatStopRun)
	s.route("GET /api/chat/channels", userFiltered, s.handleChatChannels)
	s.route("POST /api/chat/channels/telegram/link", userFiltered, s.handleChatChannels)
	s.route("DELETE /api/chat/channels/telegram", userFiltered, s.handleChatChannels)
	s.route("GET /api/chat/questions", userFiltered, s.handleChatQuestions)
	s.route("GET /api/chat/questions/{id}", userFiltered, s.handleChatQuestion)
	s.route("DELETE /api/chat/questions/{id}", userFiltered, s.handleChatClose)
	s.route("POST /api/chat/questions/{id}/answer", userFiltered, s.handleChatAnswer)
	s.route("POST /api/chat/questions/{id}/redeliver", userFiltered, s.handleChatRedeliver)
	s.route("GET /api/settings/chat", admin, s.handleChatSettings)
	s.route("PUT /api/settings/chat", admin, s.handleChatSettings)
	s.route("GET /api/settings/chat/telegram", admin, s.handleTelegramSettings)
	s.route("PUT /api/settings/chat/telegram", admin, s.handleTelegramSettings)
	s.route("DELETE /api/settings/chat/telegram", admin, s.handleTelegramSettings)

	// Public config endpoint for the SPA to determine auth mode before
	// attempting to authenticate. In proxy mode a 401 on /api/auth/me
	// should show "Session expired" not the local login form.
	s.route("GET /api/auth/config", public, s.handleAuthConfig)

	// Login/logout routes are public so unauthenticated clients can reach them.
	s.route("GET /api/auth/oidc/login", public, s.handleOIDCLogin)
	s.route("GET /api/auth/oidc/callback", public, s.handleOIDCCallback)
	s.route("POST /api/auth/login", public, s.handleLogin)
	s.route("POST /api/auth/logout", public, s.handleLogout)

	// API keys (auth.mode=local/proxy/oidc only; 404 in none mode, issue #268)
	s.route("GET /api/auth/keys", user, s.handleListAPIKeys)
	s.route("POST /api/auth/keys", user, s.handleCreateAPIKey)
	s.route("DELETE /api/auth/keys/{id}", user, s.handleRevokeAPIKey)
	s.route("GET /api/settings/api-key-expiry", user, s.handleGetAPIKeyExpirySettings)
	s.route("PUT /api/settings/api-key-expiry", admin, s.handleSetAPIKeyExpirySettings)
	s.route("GET /api/settings/internal-tls-status", admin, s.handleGetInternalTLSStatus)
	s.route("POST /api/settings/internal-tls/rotate", admin, s.handleRotateInternalTLS)
	s.route("POST /api/settings/internal-tls/retire", admin, s.handleRetireInternalTLS)
	s.route("GET /api/metrics/status", user, s.handleMetricsStatus)
	s.route("GET /api/metrics/summary", userFiltered, s.handleMetricsSummary)

	s.route("GET /api/instances", userFiltered, s.handleList)
	s.route("POST /api/instances", user, s.handleCreate)
	// Pre-flight only: the create-instance dialog calls this before
	// closing itself -- see handleCheckCreate's own doc comment.
	s.route("POST /api/instances/check", user, s.handleCheckCreate)
	s.route("POST /api/instances/{id}/save-as-template", owner, s.handleSaveInstanceAsTemplate)
	s.route("GET /api/instances/{id}", owner, s.handleGet)
	s.route("GET /api/instances/{id}/metrics", owner, s.handleInstanceMetrics)
	s.route("GET /api/instances/{id}/agenthive-access/key", owner, s.handleGetInstanceAccessKeyMetadata)
	s.route("POST /api/instances/{id}/agenthive-access/rotate", owner, s.handleRotateInstanceAccessKey)
	s.route("GET /api/instances/{id}/tasks", owner, s.handleListTasks)
	s.route("POST /api/agent/runs/{id}/ended", user, s.handleRunEnded)
	s.route("POST /api/agent/questions", user, s.handleAgentQuestion)
	s.route("POST /api/agent/questions/{id}/take", user, s.handleAgentTakeQuestion)
	s.route("GET /api/agent/peers", user, s.handleAgentPeers)
	s.route("POST /api/agent/peers/ask", user, s.handleAgentAskPeer)
	s.route("GET /api/instances/{id}/sessions", owner, s.handleListSessions)
	s.route("POST /api/instances/{id}/sessions", owner, s.handleCreateSession)
	s.route("DELETE /api/instances/{id}/sessions/{name}", owner, s.handleDeleteSession)
	s.route("POST /api/instances/{id}/tasks", owner, s.handleStartTask)
	s.route("GET /api/instances/{id}/tasks/{taskId}", owner, s.handleGetTask)
	s.routeSensitive("GET /api/instances/{id}/tasks/{taskId}/output", owner, s.handleTaskOutput)
	s.routeSensitive("GET /api/instances/{id}/tasks/{taskId}/handoff", owner, s.handleTaskHandoff)
	s.routeSensitive("GET /api/instances/{id}/handoff", owner, s.handleTaskModeHandoff)
	s.routeSensitive("GET /api/instances/{id}/handoffs", owner, s.handleTaskModeHandoffs)
	s.routeSensitive("GET /api/instances/{id}/tasks/{taskId}/logs", owner, s.handleTaskLogs)
	s.route("DELETE /api/instances/{id}/tasks/{taskId}", owner, s.handleCancelTask)
	s.route("GET /api/instances/{id}/details", owner, s.handleDetails)
	s.route("PUT /api/instances/{id}", owner, s.handleUpdate)
	// Pre-flight for Edit: the edit dialog calls this before saving, so
	// hostname conflicts are shown before the dialog closes (issue #106).
	s.route("POST /api/instances/{id}/check", owner, s.handleCheckUpdate)
	s.route("DELETE /api/instances/{id}", owner, s.handleDelete)
	s.route("PUT /api/instances/{id}/deletion-protection", owner, s.handleSetDeletionProtection)
	// Rolls the instance's pods to pick up Secret/ConfigMap changes an
	// edit made (the "Restart pending" badge) -- issue #48.
	s.route("POST /api/instances/{id}/restart", owner, s.handleRestart)
	s.route("POST /api/instances/{id}/buildkit/reset-cache", owner, s.handleResetBuildCache)
	s.route("POST /api/instances/{id}/restart-process", owner, s.handleRestartProcess)
	// Starts a new run of a finished task-mode instance (issue #194).
	s.route("POST /api/instances/{id}/rerun", owner, s.handleRerun)
	s.route("POST /api/instances/{id}/workspace", owner, s.handleOpenWorkspace)
	s.routeRaw("POST /api/instances/{id}/files", owner, s.handleUploadFile)
	s.route("GET /api/instances/{id}/workspace", owner, s.handleGetWorkspace)
	s.route("DELETE /api/instances/{id}/workspace", owner, s.handleCloseWorkspace)
	s.routeSensitive("GET /api/instances/{id}/workspace/shell", owner, s.handleWorkspaceShell)
	// Re-renders the instance with current chart/settings (#240).
	s.route("POST /api/instances/{id}/update", owner, s.handleUpdateInstance)
	// Shut down / start an agent (issue #220).
	s.route("POST /api/instances/{id}/stop", owner, s.handleStop)
	s.route("POST /api/instances/{id}/start", owner, s.handleStart)
	s.route("GET /api/instances/{id}/stop-preview", owner, s.handleStopPreview)
	// Bulk update all outdated instances (#240).
	s.route("POST /api/instances/update-all", userFiltered, s.handleUpdateAll)
	// Move selected agents to a toolbox image from the Harness catalog.
	s.route("POST /api/instances/move-toolbox-image", admin, s.handleMoveToolboxImage)

	// Subtree pattern (trailing slash): matches this path and everything
	// below it (ttyd's token/ws/etc. requests) -- see terminal.go's doc
	// comment for why no path rewriting happens on ttyd's own side.
	s.routeSensitive("GET /api/instances/{id}/terminal/", owner, s.handleInstanceTerminal)
	s.routeSensitive("GET /api/instances/{id}/terminal-history", owner, s.handleTerminalHistory)
	// Same subtree convention as the terminal route above, for the
	// browser sidecar's web UI (noVNC + assets + its websockify
	// websocket, all path-relative) -- see browser.go for the webauth
	// login the proxy performs on the admin's behalf.
	s.routeSensitive("GET /api/instances/{id}/browser/", owner, s.handleInstanceBrowser)
	// Extension surface proxy: /api/instances/{id}/surfaces/{capability}/{key}/
	s.routeSensitive("GET /api/instances/{id}/surfaces/{capability}/{key}/", owner, s.handleInstanceSurface)
	s.routeSensitive("GET /api/instances/{id}/password", owner, s.handleGetInstancePasswords)
	s.route("GET /api/instances/{id}/skills/outdated", owner, s.handleGetSkillsOutdated)
	// Exact path, not a subtree like the terminal route above: this is
	// one logical WebSocket connection with no sub-resources of its own
	// (see shell.go).
	s.routeSensitive("GET /api/instances/{id}/shell", owner, s.handleInstanceShell)
	s.routeSensitive("GET /api/instances/{id}/logs", owner, s.handleInstanceLogs)
	// Save that running instance's config (login + session history) onto
	// AgentHive's own saved-configs PVC -- see instances.Provisioner.
	// SaveConfig and issue #3. Independent of Delete: an admin saves
	// explicitly, whenever, not as a delete-time checkbox.
	s.route("POST /api/instances/{id}/save-config", owner, s.handleSaveConfig)
	// Agent backups (#1076): a one-time link, then the download.
	s.routeSensitive("POST /api/restores", admin, s.handleUploadRestore, true)
	s.routeSensitive("POST /api/restores/{id}/preview", admin, s.handleRestorePreview)
	s.routeSensitive("POST /api/restores/{id}/apply", admin, s.handleRestoreApply)
	s.routeSensitive("GET /api/restores/{id}", admin, s.handleGetRestore)
	s.routeSensitive("GET /api/restores/current", admin, s.handleGetCurrentRestore)
	s.routeSensitive("DELETE /api/restores/{id}", admin, s.handleDeleteRestore)
	// Restore status for every signed-in user (banner on every page).
	s.route("GET /api/restore-status", user, s.handleRestoreStatus)
	s.routeSensitive("POST /api/instances/{id}/backups", owner, s.handleCreateBackup)
	s.routeSensitive("GET /api/instance-backups/{token}", user, s.handleDownloadBackup)
	// Agent restores (#1077): the passphrase is in the request body only.
	s.routeSensitive("POST /api/instance-restores/preview", user, s.handlePreviewAgentRestore, true)
	s.routeSensitive("POST /api/instances/restore", user, s.handleRestoreNewAgent, true)
	// Agent rollback (#1077 PR B): roll back an existing agent from a backup file.
	s.routeSensitive("POST /api/instances/{id}/restore/preview", owner, s.handlePreviewRollback, true)
	s.routeSensitive("POST /api/instances/{id}/restore", owner, s.handleRollback, true)
	// Control-plane backups (#995): the capability ID is redacted from logs.
	s.routeSensitive("POST /api/backups", admin, s.handleCreateControlPlaneBackup)
	s.routeSensitive("GET /api/backups/{id}/download", admin, s.handleDownloadControlPlaneBackup)
	s.route("GET /api/backups/options", admin, s.handleBackupOptions)
	// Admin-only: transfer ownership of an instance to another user.
	s.route("PUT /api/instances/{id}/owner", admin, s.handleTransferOwner)
	// Admin-only: every owner subject with what it owns, and moving all
	// of one subject's objects to another (issue #275), e.g. after an
	// auth.mode switch changed every user's subject.
	s.route("GET /api/owners", admin, s.handleListOwners)
	s.route("GET /api/quota", user, s.handleGetQuota)
	s.route("POST /api/owners/rekey", admin, s.handleRekeyOwner)

	s.route("GET /api/saved-configs", userFiltered, s.handleListSavedConfigs)
	s.route("DELETE /api/saved-configs/{id}", owner, s.handleDeleteSavedConfig)
	// "Access files" on a saved config -- a terminal into a helper pod
	// holding its extracted files (configeditor.go, issue #25).
	s.route("POST /api/saved-configs/{id}/edit-session", owner, s.handleStartEditSession)
	s.route("DELETE /api/saved-configs/{id}/edit-session", owner, s.handleDiscardEditSession)
	s.routeSensitive("GET /api/saved-configs/{id}/edit-session/shell", owner, s.handleEditSessionShell)
	s.route("POST /api/saved-configs/{id}/edit-session/save", owner, s.handleSaveEditSession)

	s.route("GET /api/credentials", userFiltered, s.handleListCredentials)
	s.route("POST /api/credentials", user, s.handleCreateCredential)
	s.route("PUT /api/credentials/{id}", owner, s.handleUpdateCredential)
	s.route("DELETE /api/credentials/{id}", owner, s.handleDeleteCredential)
	s.route("PUT /api/credentials/{id}/shared", admin, s.handleShareCredential)

	s.route("GET /api/custom-skills", user, s.handleListCustomSkills)
	s.route("POST /api/custom-skills", admin, s.handleCreateCustomSkill)
	s.route("GET /api/custom-skills/{name}", user, s.handleGetCustomSkill)
	s.route("PUT /api/custom-skills/{name}", admin, s.handleUpdateCustomSkill)
	s.route("DELETE /api/custom-skills/{name}", admin, s.handleDeleteCustomSkill)

	s.route("GET /api/repositories", userFiltered, s.handleListRepositories)
	s.route("POST /api/repositories", user, s.handleCreateRepository)
	s.route("PUT /api/repositories/{id}", owner, s.handleUpdateRepository)
	s.route("DELETE /api/repositories/{id}", owner, s.handleDeleteRepository)
	s.route("PUT /api/repositories/{id}/shared", admin, s.handleShareRepository)

	s.route("GET /api/templates", user, s.handleListTemplates)
	s.route("POST /api/templates", user, s.handleCreateTemplate)
	s.route("GET /api/templates/{id}", user, s.handleGetTemplate)
	s.route("PUT /api/templates/{id}", user, s.handleUpdateTemplate)
	s.route("DELETE /api/templates/{id}", user, s.handleDeleteTemplate)
	s.route("GET /api/teams", user, s.handleListTeams)
	s.route("POST /api/teams", user, s.handleCreateTeam)
	s.route("GET /api/teams/candidates", user, s.handleTeamCandidates)
	s.route("GET /api/teams/{id}", user, s.handleGetTeam)
	s.route("PUT /api/teams/{id}", user, s.handleUpdateTeam)
	s.route("DELETE /api/teams/{id}", user, s.handleDeleteTeam)
	s.route("POST /api/templates/{id}/reset", user, s.handleResetTemplate)
	s.route("PUT /api/templates/{id}/hidden", user, s.handleSetTemplateHidden)
	s.route("GET /api/webhooks", user, s.handleListWebhooks)
	s.route("POST /api/webhooks", user, s.handleCreateWebhook)
	s.route("GET /api/webhooks/{id}", user, s.handleGetWebhook)
	s.route("PUT /api/webhooks/{id}", user, s.handleUpdateWebhook)
	s.route("DELETE /api/webhooks/{id}", user, s.handleDeleteWebhook)
	s.route("POST /api/webhooks/{id}/rotate-secret", user, s.handleRotateWebhookSecret)
	s.route("POST /api/webhooks/{id}/test", user, s.handleTestWebhook)
	s.route("POST /api/webhooks/preview", user, s.handlePreviewWebhook)
	s.routeWebhookReceiver("POST /hooks/{id}", s.handleWebhookDelivery)

	s.route("GET /api/agent-defaults", user, s.handleGetAgentDefaults)
	s.route("PUT /api/agent-defaults", admin, s.handleSetAgentDefaults)
	s.route("GET /api/agent-resource-defaults", user, s.handleGetAgentResourceDefaults)
	s.route("PUT /api/agent-resource-defaults", admin, s.handleSetAgentResourceDefaults)
	s.route("GET /api/agent-image-overrides", admin, s.handleGetAgentImageOverrides)
	s.route("PUT /api/agent-image-overrides/{definitionID}", admin, s.handlePutAgentImageOverride)
	s.route("DELETE /api/agent-image-overrides/{definitionID}", admin, s.handleDeleteAgentImageOverride)
	s.route("GET /api/storage-defaults", user, s.handleGetStorageDefaults)
	s.route("PUT /api/storage-defaults", admin, s.handleSetStorageDefaults)

	// Read-only, no Settings-panel counterpart (unlike storage-class
	// below): RuntimeClassName is a per-instance, opt-in choice the
	// create/edit form offers directly, not a fleet-wide default.
	s.route("GET /api/runtime-classes", user, s.handleListRuntimeClasses)

	s.route("GET /api/settings/harness-tool-images", user, s.handleListHarnessToolImages)
	s.route("GET /api/settings/task-handoff", user, s.handleGetTaskHandoffSettings)
	s.route("PUT /api/settings/task-handoff", admin, s.handleSetTaskHandoffSettings)
	s.route("GET /api/settings/helper", admin, s.handleGetHelperSettings)
	s.route("PUT /api/settings/helper", admin, s.handleSetHelperSettings)
	s.route("GET /api/helper", user, s.handleGetHelper)
	s.route("POST /api/helper/questions", user, s.handleAskHelper)
	s.route("GET /api/helper/questions/{id}", user, s.handleGetHelperQuestion)
	s.route("DELETE /api/helper/questions/{id}", user, s.handleCancelHelperQuestion)
	s.route("PUT /api/settings/harness-tool-images", admin, s.handleSetHarnessToolImages)
	s.route("GET /api/settings/harness-runtime-image", admin, s.handleGetHarnessRuntimeImage)
	s.route("PUT /api/settings/harness-runtime-image", admin, s.handleSetHarnessRuntimeImage)

	s.route("GET /api/settings/storage-class", admin, s.handleGetStorageClassSettings)
	s.route("PUT /api/settings/storage-class", admin, s.handleSetStorageClassSettings)

	s.route("GET /api/settings/npm-registry", admin, s.handleGetNPMRegistry)
	s.route("PUT /api/settings/npm-registry", admin, s.handleSetNPMRegistry)
	s.route("GET /api/settings/domain", user, s.handleGetDomainSettings)
	s.route("PUT /api/settings/domain", admin, s.handleSetDomainSettings)

	s.route("GET /api/settings/agent-egress", user, s.handleGetAgentEgressSettings)
	s.route("GET /api/settings/node-scheduling", user, s.handleGetNodeSchedulingSettings)
	s.route("PUT /api/settings/node-scheduling", admin, s.handleSetNodeSchedulingSettings)
	s.route("GET /api/settings/custom-pod-labels", user, s.handleGetCustomPodLabelsSettings)
	s.route("PUT /api/settings/custom-pod-labels", admin, s.handleSetCustomPodLabelsSettings)

	s.route("GET /api/settings/routing", admin, s.handleGetRoutingSettings)
	s.route("PUT /api/settings/routing", admin, s.handleSetRoutingSettings)
	s.route("GET /api/settings/network-policy", admin, s.handleGetNetworkPolicySettings)
	s.route("PUT /api/settings/network-policy", admin, s.handleSetNetworkPolicySettings)
	s.route("PUT /api/settings/network", admin, s.handleSetNetworkSettings)
	s.route("GET /api/settings/agent-quota", admin, s.handleGetAgentQuotaSettings)
	s.route("PUT /api/settings/agent-quota", admin, s.handleSetAgentQuotaSettings)
	s.route("GET /api/settings/sandbox-permission-sets", user, s.handleSandboxPermissionSets)
	s.route("POST /api/settings/sandbox-permission-sets", admin, s.handleSandboxPermissionSets)
	s.route("PUT /api/settings/sandbox-permission-sets/{name}", admin, s.handleSandboxPermissionSets)
	s.route("DELETE /api/settings/sandbox-permission-sets/{name}", admin, s.handleSandboxPermissionSets)
	s.route("POST /api/settings/network-policy/preview", admin, s.handlePreviewNetworkPolicy)
	s.route("GET /api/egress-presets", user, s.handleListEgressPresets)
	s.route("POST /api/egress-proxy/check", user, s.handleCheckEgressProxy)
	s.route("GET /api/egress-presets/{name}", user, s.handleGetEgressPreset)
	s.route("POST /api/egress-presets", admin, s.handleCreateEgressPreset)
	s.route("PUT /api/egress-presets/{name}", admin, s.handleUpdateEgressPreset)
	s.route("DELETE /api/egress-presets/{name}", admin, s.handleDeleteEgressPreset)
	s.route("POST /api/egress-presets/{name}/reset", admin, s.handleResetEgressPreset)
	s.route("POST /api/egress-presets/{name}/preview", admin, s.handlePreviewEgressPreset)
	s.route("GET /api/instances/{id}/network", owner, s.handleInstanceNetwork)
	s.route("POST /api/instances/{id}/network/preview", owner, s.handlePreviewInstanceNetwork)

	s.route("GET /api/settings/capability-namespace-defaults", admin, s.handleGetCapabilityNamespaceDefaults)
	s.route("PUT /api/settings/capability-namespace-defaults", admin, s.handleSetCapabilityNamespaceDefaults)

	s.route("GET /api/settings/llm-endpoints", user, s.handleGetLLMEndpoints)
	s.route("PUT /api/settings/llm-endpoints", admin, s.handleSetLLMEndpoints)

	s.route("GET /api/settings/user-field-gating", user, s.handleGetUserFieldGatingSettings)
	s.route("PUT /api/settings/user-field-gating", admin, s.handleSetUserFieldGatingSettings)

	// Image build recipes and build target (issue #842)
	s.route("GET /api/images/recipes", admin, s.handleListImageRecipes)
	s.route("POST /api/images/recipes", admin, s.handleCreateImageRecipe)
	s.route("GET /api/images/recipes/{name}", admin, s.handleGetImageRecipe)
	s.route("PUT /api/images/recipes/{name}", admin, s.handleUpdateImageRecipe)
	s.route("DELETE /api/images/recipes/{name}", admin, s.handleDeleteImageRecipe)
	s.route("POST /api/images/recipes/{name}/reset", admin, s.handleResetImageRecipe)
	s.route("POST /api/images/recipes/{name}/build", admin, s.handleStartImageBuild)
	s.route("GET /api/images/builds", admin, s.handleListImageBuilds)
	s.route("GET /api/images/builds/{id}", admin, s.handleGetImageBuild)
	s.route("GET /api/images/builds/{id}/logs", admin, s.handleImageBuildLogs)
	s.route("POST /api/images/builds/{id}/cancel", admin, s.handleCancelImageBuild)
	s.route("GET /api/settings/image-build-target", admin, s.handleGetImageBuildTarget)
	s.route("PUT /api/settings/image-build-target", admin, s.handleSetImageBuildTarget)
	s.route("POST /api/settings/image-build-target/check", admin, s.handleCheckImageBuildTarget)

	// Capability catalog API (issue #323)
	s.route("GET /api/capabilities", user, s.handleListCapabilities)
	s.route("GET /api/agent-definitions", user, s.handleListAgentDefinitions)
	s.route("GET /api/agent-definitions/admin", admin, s.handleListAdminAgentDefinitions)
	s.route("POST /api/agent-definitions", admin, s.handlePostAgentDefinition)
	s.route("GET /api/agent-definitions/{id}", admin, s.handleGetAgentDefinition)
	s.route("PUT /api/agent-definitions/{id}", admin, s.handlePutAgentDefinition)
	s.route("DELETE /api/agent-definitions/{id}", admin, s.handleDeleteAgentDefinition)
	s.route("POST /api/agent-definitions/{id}/reset", admin, s.handleResetAgentDefinition)
	s.route("POST /api/agent-definitions/validate", admin, s.handleValidateAgentDefinition)
	s.route("GET /api/capabilities/{id}", user, s.handleGetCapability)
	s.route("PUT /api/capabilities/{id}", admin, s.handleUpdateCapability)
	s.route("POST /api/capabilities/{id}/validate", admin, s.handleValidateCapability)
	s.route("GET /api/capabilities/{id}/definition", admin, s.handleGetCapabilityDefinition)
	s.route("POST /api/capabilities/{id}/reset", admin, s.handleResetCapability)
	s.route("PUT /api/capabilities/{id}/skill", admin, s.handleSetCapabilitySkill)
	s.route("DELETE /api/capabilities/{id}/skill", admin, s.handleDeleteCapabilitySkill)
	s.route("GET /api/capabilities/{id}/fleet-settings", admin, s.handleGetCapabilityFleetSettings)
	s.route("PUT /api/capabilities/{id}/fleet-settings", admin, s.handleSetCapabilityFleetSettings)
	s.route("GET /api/capabilities/buildkit/isolation", user, s.handleGetBuildkitIsolationSettings)
	// Pre-issue-#5 names for the same two routes, kept so existing API
	// clients don't break.
	s.route("GET /api/settings/litellm-endpoints", user, s.handleGetLLMEndpoints)
	s.route("PUT /api/settings/litellm-endpoints", admin, s.handleSetLLMEndpoints)
	// Removed aliases stay explicit 404s so they cannot fall through to the
	// static UI for GET requests. Unknown API paths naturally return 404.
	for _, path := range []string{
		"/api/settings/harness-capability-images",
		"/api/settings/harness-capability-resources",
		"/api/settings/harness-capability-labels",
		"/api/settings/harness-skills",
		"/api/settings/k8s-sandbox",
		"/api/settings/buildkit",
	} {
		for _, method := range []string{"GET", "POST", "PUT", "PATCH", "DELETE"} {
			s.mux.HandleFunc(method+" "+path, http.NotFound)
		}
	}

	// OpenAPI spec endpoint: public, serves the embedded spec as JSON for
	// client generation and the interactive viewer.
	s.route("GET /api/openapi.json", public, s.handleOpenAPIJSON)

	// Built-in documentation has its own public subtree and never falls back
	// to the admin UI for missing pages or assets.
	s.route("GET /docs", public, s.handleDocsRedirect)
	s.route("GET /docs/{path...}", public, s.handleDocs)

	// Static admin UI last, as the catch-all.
	s.route("GET /{path...}", public, s.handleStatic)
}

func (s *Server) handleAuthConfig(w http.ResponseWriter, _ *http.Request) {
	config := map[string]interface{}{"mode": string(s.authMode), "localEnabled": s.localAuth != nil}
	if s.authMode == AuthModeOIDC && s.oidcAuth != nil {
		config["oidcDisplayName"] = s.oidcAuth.config.DisplayName
	}
	writeJSON(w, http.StatusOK, config)
}

// SetInternalTLSStatus provides the read-only internal TLS controller state.
func (s *Server) SetInternalTLSStatus(status func(context.Context) map[string]interface{}) {
	s.internalTLSStatus = status
}

// SetInternalTLSRotation configures the audited administrative CA rotation action.
func (s *Server) SetInternalTLSRotation(rotate func(context.Context) (map[string]interface{}, string, error)) {
	s.internalTLSRotate = rotate
}

func (s *Server) handleRotateInternalTLS(w http.ResponseWriter, r *http.Request) {
	if s.internalTLSRotate == nil {
		writeError(w, http.StatusServiceUnavailable, errors.New("internal TLS rotation is unavailable"))
		return
	}
	status, reason, err := s.internalTLSRotate(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if reason != "" {
		message := "CA rotation is unavailable"
		switch reason {
		case "switch_in_progress":
			message += ": a CA switch is already in progress"
		case "cert_manager":
			message += ": cert-manager manages the in-cluster certificate"
		}
		writeJSON(w, http.StatusConflict, map[string]string{"error": message, "reason": reason})
		return
	}
	writeJSON(w, http.StatusAccepted, status)
}

// SetInternalTLSRetire configures the audited administrative CA retirement action.
func (s *Server) SetInternalTLSRetire(retire func(context.Context) (map[string]interface{}, string, error)) {
	s.internalTLSRetire = retire
}

func (s *Server) handleRetireInternalTLS(w http.ResponseWriter, r *http.Request) {
	if s.internalTLSRetire == nil {
		writeError(w, http.StatusServiceUnavailable, errors.New("internal TLS retirement is unavailable"))
		return
	}
	status, reason, err := s.internalTLSRetire(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if reason != "" {
		message := "CA retirement is unavailable"
		switch reason {
		case "not_retiring":
			message += ": no CA switch is waiting to retire the old CA"
		case "cert_manager":
			message += ": cert-manager manages the in-cluster certificate"
		}
		writeJSON(w, http.StatusConflict, map[string]string{"error": message, "reason": reason})
		return
	}
	writeJSON(w, http.StatusAccepted, status)
}

func (s *Server) handleGetInternalTLSStatus(w http.ResponseWriter, r *http.Request) {
	if s.internalTLSStatus == nil {
		writeJSON(w, http.StatusOK, map[string]interface{}{"mode": "built-in", "ready": true, "reason": "", "phase": "stable", "activeSource": "builtin", "activeSecret": "agenthive-internal-tls-active", "activeCAFingerprint": "", "oldCAFingerprint": "", "newCAFingerprint": "", "startedAt": "", "publishedAt": "", "retireAt": "", "caExpiresAt": "", "automaticRotationAt": "", "switchInProgress": false, "rotationAvailable": true, "rotationUnavailableReason": "", "retireAvailable": false})
		return
	}
	writeJSON(w, http.StatusOK, s.internalTLSStatus(r.Context()))
}

// handleOpenAPIJSON serves the precomputed embedded OpenAPI spec as JSON.
func (s *Server) handleOpenAPIJSON(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-cache")
	if id := identityFromContext(r.Context()); id.Via == "api-key" && id.APIKeyScope == "instance" {
		filtered, err := filterInstanceOpenAPI([]byte(s.openAPISpecJSON))
		if err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		_, _ = w.Write(filtered)
		return
	}
	_, _ = io.WriteString(w, s.openAPISpecJSON)
}

func filterInstanceOpenAPI(data []byte) ([]byte, error) {
	var doc map[string]any
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	paths, ok := doc["paths"].(map[string]any)
	if !ok {
		return nil, errors.New("OpenAPI document has no paths")
	}
	methods := map[string]bool{"get": true, "head": true, "post": true, "put": true, "patch": true, "delete": true}
	for path, raw := range paths {
		ops, ok := raw.(map[string]any)
		if !ok {
			delete(paths, path)
			continue
		}
		for method := range ops {
			if !methods[method] {
				continue
			}
			if !instanceAllowedPatterns[strings.ToUpper(method)+" "+path] {
				delete(ops, method)
			}
		}
		// Path-level parameters do not describe an operation and must not
		// leave a path behind after every method has been filtered out.
		hasOperation := false
		for method := range ops {
			if methods[method] {
				hasOperation = true
				break
			}
		}
		if !hasOperation {
			delete(paths, path)
		}
	}
	return json.Marshal(doc)
}

func openAPISpecJSON() ([]byte, error) {
	return openAPISpecJSONFrom(openapi.FS)
}

func openAPISpecJSONFrom(specFS fs.FS) ([]byte, error) {
	data, err := fs.ReadFile(specFS, "openapi.yaml")
	if err != nil {
		return nil, fmt.Errorf("reading embedded spec: %w", err)
	}
	var spec any
	if err := yaml.Unmarshal(data, &spec); err != nil {
		return nil, fmt.Errorf("parsing embedded spec: %w", err)
	}
	jsonData, err := json.MarshalIndent(spec, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("encoding embedded spec: %w", err)
	}
	return append(jsonData, '\n'), nil
}

// handleDocsRedirect adds the trailing slash required for directory-style docs URLs.
func (s *Server) handleDocsRedirect(w http.ResponseWriter, r *http.Request) {
	http.Redirect(w, r, "/docs/", http.StatusPermanentRedirect)
}

// ownPagesCSPHeader is sent with AgentHive's own pages: the UI and the docs.
// Only AgentHive itself may show them in a frame. Proxied agent pages have
// their own policies (proxyheaders.go, genericsurface.go, surface_auth.go).
const ownPagesCSPHeader = "frame-ancestors 'self'"

var contentHashedAsset = regexp.MustCompile(`\.[0-9a-fA-F]{8,}\.`)

// docsContentType returns an explicit Content-Type for known docs file
// extensions.  Returns "" when the extension is not handled here and
// http.ServeContent should auto-detect.
func docsContentType(name string) string {
	switch {
	case strings.HasSuffix(name, ".md"):
		return "text/markdown; charset=utf-8"
	case strings.HasSuffix(name, ".txt"):
		return "text/plain; charset=utf-8"
	}
	return ""
}

// handleDocs serves generated documentation from a rooted filesystem. It has
// no SPA fallback, and os.Root prevents paths and symlinks escaping docsDir.
func (s *Server) handleDocs(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Security-Policy", ownPagesCSPHeader)
	root, err := os.OpenRoot(s.docsDir)
	if err != nil {
		s.docsDirWarn.Do(func() { log.Printf("documentation directory is unavailable") })
		docsNotFound(w)
		return
	}
	defer root.Close()

	rel := strings.TrimPrefix(r.URL.Path, "/docs/")
	if rel == "" {
		rel = "index.html"
	}
	clean := path.Clean("/" + rel)
	if clean == "/" || clean == "/." {
		clean = "/index.html"
	}
	name := strings.TrimPrefix(clean, "/")
	file, err := root.Open(name)
	if err != nil {
		docsNotFound(w)
		return
	}
	info, err := file.Stat()
	if err != nil {
		file.Close()
		docsNotFound(w)
		return
	}
	if info.IsDir() {
		file.Close()
		file, err = root.Open(path.Join(name, "index.html"))
		if err != nil {
			docsNotFound(w)
			return
		}
		info, err = file.Stat()
		if err != nil || !info.Mode().IsRegular() {
			file.Close()
			docsNotFound(w)
			return
		}
	} else if !info.Mode().IsRegular() {
		file.Close()
		docsNotFound(w)
		return
	}
	defer file.Close()
	data, err := io.ReadAll(file)
	if err != nil {
		docsNotFound(w)
		return
	}

	etagBytes := sha256.Sum256(data)
	etag := `"` + hex.EncodeToString(etagBytes[:16]) + `"`
	w.Header().Set("ETag", etag)
	if strings.HasSuffix(name, ".html") {
		w.Header().Set("Cache-Control", "no-cache")
	} else if contentHashedAsset.MatchString(path.Base(name)) {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		w.Header().Set("Cache-Control", "no-cache")
	}
	if r.Header.Get("If-None-Match") == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	// Set explicit Content-Type for Markdown and plain text so agents
	// receive the correct MIME rather than relying on ServeContent's
	// mime.TypeByExtension (which may vary by Go version).
	if ct := docsContentType(name); ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	http.ServeContent(w, r, path.Base(name), info.ModTime(), bytes.NewReader(data))
}

func docsNotFound(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	http.NotFound(w, nil)
}

// handleStatic serves the built UI (issue #276). The content-hashed
// bundles under /assets/ never change under a given name, so browsers may
// keep them for a year. Everything else -- index.html above all, which
// names the current build's bundles -- must be revalidated on every load:
// without a Cache-Control header browsers cache it heuristically (from
// Last-Modified), which kept the previous build's page after an upgrade
// and, behind an authenticating proxy, kept serving the UI from cache
// after sign-out instead of letting the proxy redirect to the IdP.
//
// SPA fallback (issue #252): for unknown page paths (e.g. /agents/abc123/terminal)
// that don't map to a static file, serve index.html so the client-side router
// can handle them. Paths under /api/ and /assets/ are excluded from the fallback.
func (s *Server) handleStatic(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Security-Policy", ownPagesCSPHeader)
	p := r.URL.Path

	// /assets/ files: long-lived cache; missing asset → 404 (no fallback).
	if strings.HasPrefix(p, "/assets/") {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		http.FileServer(http.Dir(s.webDir)).ServeHTTP(&noStoreErrors{ResponseWriter: w}, r)
		return
	}

	// Everything else: no-cache, content ETag.
	w.Header().Set("Cache-Control", "no-cache")
	r.Header.Del("If-Modified-Since")

	fs := http.FileServer(http.Dir(s.webDir))

	// Check if the file exists by looking for it on disk.
	existing := s.staticETag(p)
	if existing != "" {
		// File exists — serve it normally with ETag.
		w.Header().Set("ETag", existing)
		fs.ServeHTTP(w, r)
		return
	}

	// File doesn't exist. SPA fallback: serve index.html for page paths
	// only. Not under /api/, and not for a missing file-like path
	// (/favicon.ico, /robots.txt): an extension in the last segment means a
	// file was asked for, and answering with the page (200, text/html)
	// would hide the 404. UI routes never have one (/agents/<id>/<tab>).
	if !strings.HasPrefix(p, "/api/") && !strings.Contains(path.Base(p), ".") {
		if etag := s.staticETag("/"); etag != "" {
			w.Header().Set("ETag", etag)
		}
		// Clone the URL so we don't mutate the original request (anything
		// that logs or audits after the handler would see "/").
		indexURL := *r.URL
		indexURL.Path = "/"
		indexReq := r.Clone(r.Context())
		indexReq.URL = &indexURL
		fs.ServeHTTP(w, indexReq)
		return
	}

	// No fallback: 404 for a missing API path or file.
	w.Header().Set("Cache-Control", "no-store")
	http.Error(w, "not found", http.StatusNotFound)
}

// staticETag is a strong ETag from the content of the file urlPath maps to
// (index.html for a directory), or "" if there's no such regular file.
// Only small root files (index.html, favicon) take this path, so hashing
// per request is cheap.
func (s *Server) staticETag(urlPath string) string {
	name := filepath.Join(s.webDir, filepath.FromSlash(path.Clean("/"+urlPath)))
	if strings.HasSuffix(urlPath, "/") {
		name = filepath.Join(name, "index.html")
	}
	data, err := os.ReadFile(name)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(data)
	return `"` + hex.EncodeToString(sum[:16]) + `"`
}

// noStoreErrors drops the long-lived caching header from error responses,
// so a missing /assets/ file (a 404 during a rolling upgrade, say) isn't
// cached as immutable.
type noStoreErrors struct {
	http.ResponseWriter
}

func (w *noStoreErrors) WriteHeader(status int) {
	if status >= 400 {
		w.Header().Set("Cache-Control", "no-store")
	}
	w.ResponseWriter.WriteHeader(status)
}

// handleAuthMe returns the authenticated caller's identity and role.
func (s *Server) handleAuthMe(w http.ResponseWriter, r *http.Request) {
	id := identityFromContext(r.Context())
	role := roleFromContext(r.Context())
	writeJSON(w, http.StatusOK, map[string]string{
		"subject": id.Subject,
		"email":   id.Email,
		"name":    id.Name,
		"role":    role,
		"mode":    string(s.authMode),
		"via":     id.Via,
	})
}

// handleLogin delegates to the LocalAuthenticator.
func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	if s.localAuth == nil {
		writeError(w, http.StatusMethodNotAllowed, errors.New("login not available in this auth mode"))
		return
	}
	s.localAuth.HandleLogin(w, r)
}

// handleLogout delegates to the LocalAuthenticator.
func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if s.oidcAuth != nil && s.localAuth != nil {
		cookie, err := r.Cookie("agenthive-session")
		if err == nil && sessionType(cookie.Value, s.oidcAuth.sessionKey) == "local" {
			s.localAuth.HandleLogout(w, r)
			return
		}
		s.oidcAuth.HandleLogout(w, r)
		return
	}
	if s.oidcAuth != nil {
		s.oidcAuth.HandleLogout(w, r)
		return
	}
	if s.localAuth == nil {
		writeError(w, http.StatusMethodNotAllowed, errors.New("logout not available in this auth mode"))
		return
	}
	s.localAuth.HandleLogout(w, r)
}

func (s *Server) handleOIDCLogin(w http.ResponseWriter, r *http.Request) {
	if s.oidcAuth == nil {
		writeError(w, http.StatusNotFound, errors.New("OIDC sign-in is not available in this auth mode"))
		return
	}
	s.oidcAuth.HandleLogin(w, r)
}

func (s *Server) handleOIDCCallback(w http.ResponseWriter, r *http.Request) {
	if s.oidcAuth == nil {
		writeError(w, http.StatusNotFound, errors.New("OIDC sign-in is not available in this auth mode"))
		return
	}
	s.oidcAuth.HandleCallback(w, r)
}

// handleListAPIKeys lists API keys for the authenticated user.
// In none mode, returns 404. Admins can see all keys; users see their own.
func (s *Server) handleListAPIKeys(w http.ResponseWriter, r *http.Request) {
	if s.apiKeyStore == nil {
		writeError(w, http.StatusNotFound, errors.New("API keys not available in this auth mode"))
		return
	}
	id := identityFromContext(r.Context())
	role := roleFromContext(r.Context())

	var ownerSubject string
	if role != "admin" {
		ownerSubject = id.Subject
	}

	keys, err := s.apiKeyStore.List(r.Context(), ownerSubject)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if keys == nil {
		keys = []*apikeys.Key{}
	}
	// Mark keys from a different auth mode as inactive.
	for _, k := range keys {
		if k.Status == "active" && !s.apiKeyOwnerValid(k.Owner) {
			k.Status = "inactive"
		}
	}
	writeJSON(w, http.StatusOK, keys)
}

func (s *Server) apiKeyOwnerValid(owner string) bool {
	if s.localAuth != nil && s.oidcAuth != nil {
		if strings.HasPrefix(owner, "local:") {
			_, ok := s.localAuth.RoleForSubject(owner)
			return ok
		}
		return ownerValidForMode(owner, AuthModeOIDC, "jwt", s.oidcAuth.config.IssuerURL)
	}
	return ownerValidForMode(owner, s.apiKeyAuthMode, s.apiKeyProxyTrust, s.apiKeyProxyIssuer)
}

func (s *Server) handleRotateInstanceAccessKey(w http.ResponseWriter, r *http.Request) {
	spec, _, _ := s.instanceFor(w, r)
	if spec == nil {
		return
	}
	resolved, err := s.instanceKeyResolver.ResolveInstanceKey(r.Context(), spec.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if !resolved.Enabled {
		writeError(w, http.StatusConflict, errors.New("instance does not have the agenthive-access capability enabled"))
		return
	}
	if s.apiKeyStore == nil {
		writeError(w, http.StatusNotFound, errors.New("API keys are not available in this auth mode"))
		return
	}
	keyID, err := s.apiKeyStore.RotateInstanceKey(r.Context(), spec.ID, spec.Namespace, "agenthive-access: orchestrator")
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if err := s.provisioner.RefreshInstanceAccessKey(r.Context(), spec.ID); err != nil {
		s.provisioner.AuditInstanceKey(r.Context(), "rotate", *spec, keyID, err)
		writeError(w, http.StatusConflict, fmt.Errorf("key rotated but restarting instance failed: %w", err))
		return
	}
	s.provisioner.AuditInstanceKey(r.Context(), "rotate", *spec, keyID, nil)
	w.WriteHeader(http.StatusNoContent)
}

type instanceAccessKeyMetadata struct {
	ID        string  `json:"id"`
	CreatedAt string  `json:"createdAt"`
	LastUsed  *string `json:"lastUsed"`
}

func (s *Server) handleGetInstanceAccessKeyMetadata(w http.ResponseWriter, r *http.Request) {
	spec, _, _ := s.instanceFor(w, r)
	if spec == nil {
		return
	}
	if s.instanceKeyResolver == nil || s.apiKeyStore == nil {
		writeError(w, http.StatusInternalServerError, errors.New("instance access key metadata is unavailable"))
		return
	}
	resolved, err := s.instanceKeyResolver.ResolveInstanceKey(r.Context(), spec.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if !resolved.Enabled || s.apiKeyStore == nil {
		writeError(w, http.StatusNotFound, errors.New("instance access key not found"))
		return
	}
	meta, found, err := s.apiKeyStore.InstanceKeyMetadata(r.Context(), spec.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if !found {
		writeError(w, http.StatusNotFound, errors.New("instance access key not found"))
		return
	}
	response := instanceAccessKeyMetadata{ID: meta["id"].(string), CreatedAt: meta["createdAt"].(string)}
	if used, ok := meta["lastUsed"].(string); ok {
		response.LastUsed = &used
	}
	writeJSON(w, http.StatusOK, response)
}

// handleCreateAPIKey creates a new API key for the authenticated user.
// Only non-key identities (session/proxy) can create keys.
// In none mode, returns 404.
func (s *Server) handleCreateAPIKey(w http.ResponseWriter, r *http.Request) {
	if s.apiKeyStore == nil {
		writeError(w, http.StatusNotFound, errors.New("API keys not available in this auth mode"))
		return
	}

	var req apikeys.CreateRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}

	// Keys cannot manage keys — only session/proxy identities can create.
	id := identityFromContext(r.Context())
	if id.Via == "api-key" {
		writeError(w, http.StatusForbidden, errors.New("cannot create API keys with an API key"))
		return
	}

	// Validate scope
	if !apikeys.ValidKeyName(req.Name) {
		writeError(w, http.StatusBadRequest, errors.New("name must be 1-64 printable characters"))
		return
	}
	if req.Scope != apikeys.ScopeFull && req.Scope != apikeys.ScopeReadOnly {
		writeError(w, http.StatusBadRequest, errors.New("scope must be \"full\" or \"read-only\""))
		return
	}

	// Check quota
	count, err := s.apiKeyStore.CountActive(r.Context(), id.Subject)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if count >= apikeys.MaxKeysPerUser {
		writeError(w, http.StatusForbidden, errors.New("quota exceeded: 10 active keys per user"))
		return
	}

	// Compute expiry
	var expiresAt time.Time
	defaultDays, maxDays := apikeys.DefaultExpiryDays, apikeys.MaxExpiryDays
	if s.agentSettings != nil {
		if days, err := s.agentSettings.GetAPIKeyDefaultExpiryDays(r.Context()); err == nil && days > 0 {
			defaultDays = days
		}
		if days, err := s.agentSettings.GetAPIKeyMaxExpiryDays(r.Context()); err == nil && days > 0 {
			maxDays = days
		}
	}
	if req.ExpiresAt != "" {
		expiresAt, err = time.Parse(time.RFC3339, req.ExpiresAt)
		if err != nil {
			writeError(w, http.StatusBadRequest, errors.New("expiresAt must be RFC3339"))
			return
		}
		if expiresAt.Before(time.Now().UTC()) {
			writeError(w, http.StatusBadRequest, errors.New("expiresAt must be in the future"))
			return
		}
		if expiresAt.Sub(time.Now().UTC()) > time.Duration(maxDays)*24*time.Hour {
			writeError(w, http.StatusBadRequest, fmt.Errorf("expiresAt exceeds maximum of %d days", maxDays))
			return
		}
	} else {
		expiresAt = time.Now().UTC().Add(time.Duration(defaultDays) * 24 * time.Hour)
	}

	// Create key
	key, err := s.apiKeyStore.CreateWithEmailVerification(r.Context(), id.Subject, id.Email, id.EmailVerified, id.Name, req.Scope, expiresAt, req.Name)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}

	// Stamp the created key ID into the audit target holder so the
	// middleware's onStart callback can include it in the audit record.
	if h := apiKeyTargetFromContext(r.Context()); h != nil {
		h.id = key.ID
	}

	writeJSON(w, http.StatusCreated, key)
}

// handleRevokeAPIKey revokes (deletes) an API key.
// Only non-key identities can revoke keys.
// In none mode, returns 404.
func (s *Server) handleRevokeAPIKey(w http.ResponseWriter, r *http.Request) {
	if s.apiKeyStore == nil {
		writeError(w, http.StatusNotFound, errors.New("API keys not available in this auth mode"))
		return
	}

	// Keys cannot manage keys.
	id := identityFromContext(r.Context())
	if id.Via == "api-key" {
		writeError(w, http.StatusForbidden, errors.New("cannot revoke API keys with an API key"))
		return
	}

	keyID := r.PathValue("id")
	if keyID == "" {
		writeError(w, http.StatusBadRequest, errors.New("key ID is required"))
		return
	}

	role := roleFromContext(r.Context())

	// Check ownership for non-admin users
	if role != "admin" {
		keys, err := s.apiKeyStore.List(r.Context(), id.Subject)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		found := false
		for _, k := range keys {
			if k.ID == keyID {
				found = true
				break
			}
		}
		if !found {
			writeError(w, http.StatusNotFound, errors.New("API key not found"))
			return
		}
	}

	err := s.apiKeyStore.Delete(r.Context(), keyID)
	if err != nil {
		if errors.Is(err, apikeys.ErrNotFound) {
			writeError(w, http.StatusNotFound, err)
			return
		}
		writeError(w, http.StatusInternalServerError, err)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

// handleGetAPIKeyExpirySettings returns the admin-configured default and
// maximum API key expiry in days.
func (s *Server) handleGetAPIKeyExpirySettings(w http.ResponseWriter, r *http.Request) {
	defaultDays, maxDays, err := s.agentSettings.GetAPIKeyExpirySettings(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if defaultDays <= 0 {
		defaultDays = apikeys.DefaultExpiryDays
	}
	if maxDays <= 0 {
		maxDays = apikeys.MaxExpiryDays
	}
	writeJSON(w, http.StatusOK, map[string]int{
		"defaultExpiryDays": defaultDays,
		"maxExpiryDays":     maxDays,
	})
}

// handleSetAPIKeyExpirySettings saves the admin-configured default and
// maximum API key expiry in days.
func (s *Server) handleSetAPIKeyExpirySettings(w http.ResponseWriter, r *http.Request) {
	var req struct {
		DefaultExpiryDays int `json:"defaultExpiryDays"`
		MaxExpiryDays     int `json:"maxExpiryDays"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if err := s.agentSettings.SetAPIKeyExpirySettings(r.Context(), req.DefaultExpiryDays, req.MaxExpiryDays); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	s.handleGetAPIKeyExpirySettings(w, r)
}

// loggedPath hides tokens that travel in the path: the one-time token of a
// backup download (#1076) and the token of a tokenized terminal or browser
// URL. Each grants access on its own, so none goes to the log.
func loggedPath(path string) string {
	if strings.HasPrefix(path, controlPlaneBackupPrefix) {
		return controlPlaneBackupPrefix + "<id>/download"
	}
	if strings.HasPrefix(path, backupDownloadPrefix) {
		return backupDownloadPrefix + "<token>"
	}
	if strings.HasPrefix(path, "/internal/transfers/") {
		return "/internal/transfers/<id>"
	}
	if _, token, _, ok := extractProxyTokenPath(path); ok && token != "" {
		return strings.Replace(path, "/t/"+token, "/t/<token>", 1)
	}
	return path
}

func withLogging(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		log.Printf("%s %s", r.Method, loggedPath(r.URL.Path))
		next.ServeHTTP(w, r)
	})
}
