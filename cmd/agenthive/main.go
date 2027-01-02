// Command agenthive is AgentHive's control-plane app: a small HTTP server
// (REST API + static admin UI) that lets an admin deploy, edit, and delete
// coding-agent instances, each as its own Helm release of
// charts/agenthive-instance in its own Kubernetes namespace.
//
// See docs/architecture.md for the overall architecture. Run via
// charts/agenthive in a real cluster; for local development against
// whatever cluster your kubeconfig points at:
//
//	go run ./cmd/agenthive
package main

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"golang.org/x/crypto/bcrypt"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/discovery"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	crtlClient "sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/vadimzharov/agenthive/internal/agenthivetls"
	"github.com/vadimzharov/agenthive/internal/agentseeds"
	"github.com/vadimzharov/agenthive/internal/apikeys"
	"github.com/vadimzharov/agenthive/internal/apiserver"
	"github.com/vadimzharov/agenthive/internal/backup"
	"github.com/vadimzharov/agenthive/internal/backup/restore"
	"github.com/vadimzharov/agenthive/internal/builtintemplates"
	"github.com/vadimzharov/agenthive/internal/capabilityseeds"
	"github.com/vadimzharov/agenthive/internal/chatclient"
	"github.com/vadimzharov/agenthive/internal/chatcommand"
	"github.com/vadimzharov/agenthive/internal/credentials"
	"github.com/vadimzharov/agenthive/internal/egresspresetseeds"
	"github.com/vadimzharov/agenthive/internal/egressproxyapi"
	"github.com/vadimzharov/agenthive/internal/egressproxyclient"
	"github.com/vadimzharov/agenthive/internal/egressproxycommand"
	"github.com/vadimzharov/agenthive/internal/helmutil"
	"github.com/vadimzharov/agenthive/internal/imagebuilds"
	"github.com/vadimzharov/agenthive/internal/instances"
	"github.com/vadimzharov/agenthive/internal/k8sutil"
	"github.com/vadimzharov/agenthive/internal/metrics"
	"github.com/vadimzharov/agenthive/internal/version"
)

// Compile-time assertions: *credentials.Manager implements all the
// interfaces that the provisioner and main.go use via type assertions.
// If these fail to compile, the concrete type no longer matches the
// expected interface — catch it at build time, not at runtime.
var _ instances.CredentialMetadataReader = (*credentials.Manager)(nil)
var _ instances.CredentialValidator = (*credentials.Manager)(nil)
var _ instances.CredentialReferenceMigrator = (*credentials.Manager)(nil)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "chat" {
		if err := chatcommand.RunCommand(context.Background(), os.Args[2:], os.Stderr); err != nil {
			log.Fatal(err)
		}
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "egress-proxy" {
		if err := egressproxycommand.RunCommand(context.Background(), os.Args[2:], os.Stderr); err != nil {
			log.Fatal(err)
		}
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "backup" {
		if err := backup.RunCommand(context.Background(), os.Args[2:], os.Stdout, os.Stderr); err != nil {
			log.Fatal(err)
		}
		return
	}
	if raw := os.Getenv("AGENTHIVE_UPLOAD_MAX_BYTES"); raw != "" {
		maxBytes, err := apiserver.ParseMaxUploadBytes(raw)
		if err != nil {
			log.Fatalf("invalid AGENTHIVE_UPLOAD_MAX_BYTES %q: %v", raw, err)
		}
		apiserver.SetMaxUploadBytes(maxBytes)
	}
	err := run()
	if errors.Is(err, context.Canceled) {
		// SIGTERM while startup waited for the Kubernetes API.
		log.Println("shutting down during startup")
		return
	}
	if err != nil {
		log.Fatal(err)
	}
}

func run() error {
	rotationPolicy, rotationPolicySet, rotationPolicyErr := agenthivetls.ReadRotationPolicy(os.LookupEnv)
	if rotationPolicyErr != nil {
		return rotationPolicyErr
	}
	if rotationPolicySet {
		log.Printf("internal TLS: test-only rotation timing overrides are enabled")
	}
	// Validate auth mode first, before any cluster client or controller setup.
	authModeEnv := os.Getenv("AGENTHIVE_AUTH_MODE")
	authMode := apiserver.AuthMode(authModeEnv)
	switch authMode {
	case "":
		log.Fatal("AGENTHIVE_AUTH_MODE is required (set to \"none\", \"local\", \"proxy\" or \"oidc\")")
	case apiserver.AuthModeNone:
		// proceed
	case apiserver.AuthModeLocal:
		// proceed — wired below after clientset is created
	case apiserver.AuthModeProxy:
		// proceed — wired below after clientset is created
	case apiserver.AuthModeOIDC:
		// proceed — wired below after clientset is created
	default:
		log.Fatalf("AGENTHIVE_AUTH_MODE=%q is not a valid mode (must be \"none\", \"local\", \"proxy\" or \"oidc\")", authMode)
	}
	var oidcConfig apiserver.OIDCConfig
	localEnabled := os.Getenv("AGENTHIVE_LOCAL_AUTH_ENABLED") == "true"
	if err := validateLocalAuthMode(authMode, localEnabled); err != nil {
		return err
	}
	if authMode == apiserver.AuthModeOIDC {
		var err error
		oidcConfig, err = oidcConfigFromEnv()
		if err != nil {
			return err
		}
		oidcConfig.LocalAccountsEnabled = localEnabled
	}

	addr := envOr("LISTEN_ADDR", ":8080")
	// web/ is a React+Vite app -- this must point at its *built* output
	// (web/dist after `cd web && npm install && npm run build`), not the
	// source tree, since there's no index.html to serve otherwise.
	webDir := envOr("WEB_DIR", "web/dist")
	// The generated documentation site. The container sets this to /app/docs;
	// source runs default to the local docs-site build output.
	docsDir := envOr("DOCS_DIR", "docs-site")
	// The namespace AgentHive's own ConfigMap-backed Store lives in --
	// NOT a namespace it manages instances inside of. Normally the
	// namespace AgentHive itself is deployed into (see
	// charts/agenthive/templates/deployment.yaml, which sets this from
	// the pod's own metadata.namespace via the downward API).
	storeNamespace := envOr("AGENTHIVE_NAMESPACE", "agenthive")
	// Where SavedConfigStore (internal/instances/savedconfigs.go) keeps
	// saved Claude/Codex config tarballs -- a PVC mounted into AgentHive's
	// own Deployment (charts/agenthive/templates/deployment.yaml), not
	// AgentHive's ConfigMap-backed Store. Defaults to a plain local
	// directory for `go run` against a real cluster without that PVC --
	// see docs/development.md's "Running locally".
	savedConfigsDir := envOr("AGENTHIVE_SAVED_CONFIGS_DIR", "/var/lib/agenthive/saved-configs")

	// (issue #1330) Signal context created before the first API call,
	// so SIGTERM during startup waits cancels the retry loop and exits
	// quickly rather than waiting for the next backoff.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// (issue #1330) Start the main listener early with a startup handler
	// that answers /healthz with 200 and everything else with 503. This
	// keeps the liveness probe happy while the Kubernetes API is being
	// reached. The real handler replaces the startup one once everything
	// is ready, on the same listener — no gap for a probe to be refused.
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	startupHandler := &startupHandler{}
	startupServer := &http.Server{
		Handler:           startupHandler,
		ReadHeaderTimeout: 10 * time.Second,
	}
	// (issue #1330) Create errCh before the startup server goroutine so
	// that Serve failures reach the select that keeps run alive.
	errCh := make(chan error, 4)
	go func() {
		if err := startupServer.Serve(listener); err != nil && err != http.ErrServerClosed {
			errCh <- fmt.Errorf("main listener: %w", err)
		}
	}()

	// First real Kubernetes API call: create the clientset.
	var restConfig *rest.Config
	var clientset kubernetes.Interface
	if err := retryWithBackoff(ctx, "connecting to the Kubernetes API", time.Second, 15*time.Second, func(context.Context) error {
		var err error
		restConfig, clientset, err = k8sutil.NewClientset()
		return err
	}); err != nil {
		return err
	}

	installer, err := helmutil.New(restConfig)
	if err != nil {
		return err
	}

	var dyn dynamic.Interface
	if err := startupRetry(ctx, "creating dynamic client", func(context.Context) error {
		dyn, err = dynamic.NewForConfig(restConfig)
		return err
	}); err != nil {
		return fmt.Errorf("creating dynamic client: %w", err)
	}
	store := instances.NewStore(clientset, dyn, storeNamespace)
	// v0.4.0 migrated the old ConfigMap instance records to AgentInstance
	// CRs and kept them as a downgrade fallback; delete them now (issue
	// #142). Refuses to start, changing nothing, if any record was never
	// migrated (an upgrade that skipped v0.4.0).
	if err := startupRetry(ctx, "removing ConfigMap instance records", func(ctx context.Context) error {
		return store.RemoveConfigMapRecords(ctx)
	}); err != nil {
		return err
	}
	if err := startupRetry(ctx, "migrating name claims", func(ctx context.Context) error {
		return store.MigrateNameClaims(ctx)
	}); err != nil {
		return fmt.Errorf("migrating name claims: %w", err)
	}
	startupRetryWarn(ctx, "sweeping leftover pending credentials", func(ctx context.Context) error {
		return store.SweepPendingCredentials(ctx)
	})
	credsManager := credentials.NewManager(clientset, storeNamespace)
	startupRetryWarn(ctx, "migrating credentials", func(ctx context.Context) error {
		return credsManager.Migrate(ctx)
	})
	startupRetryWarn(ctx, "migrating credential references", func(ctx context.Context) error {
		return store.MigrateCredentialReferences(ctx, credsManager)
	})
	if err := startupRetry(ctx, "checking capability migration marker", func(ctx context.Context) error {
		return requireCapabilityMigrationMarker(ctx, store)
	}); err != nil {
		return err
	}
	if err := startupRetry(ctx, "migrating OpenCode config seeds", func(ctx context.Context) error {
		return store.MigrateOpencodeSeeds(ctx, version.Version)
	}); err != nil {
		return fmt.Errorf("migrating OpenCode config seeds: %w", err)
	}
	agentSettings := instances.NewAgentSettingsStore(clientset, storeNamespace)
	var storedAgents []instances.StoredSpec
	if err := startupRetry(ctx, "listing existing agents", func(ctx context.Context) error {
		storedAgents, err = store.List(ctx)
		return err
	}); err != nil {
		return fmt.Errorf("checking existing agents for surface auth defaults: %w", err)
	}
	var hasStoredSettings bool
	if err := startupRetry(ctx, "checking existing settings", func(ctx context.Context) error {
		hasStoredSettings, err = agentSettings.HasStoredSettings(ctx)
		return err
	}); err != nil {
		return fmt.Errorf("checking existing settings for surface auth defaults: %w", err)
	}
	var definitions *unstructured.UnstructuredList
	if err := startupRetry(ctx, "listing agent definitions", func(ctx context.Context) error {
		definitions, err = dyn.Resource(v1alpha1.GroupVersion.WithResource("agentdefinitions")).Namespace(storeNamespace).List(ctx, metav1.ListOptions{})
		return err
	}); err != nil {
		return fmt.Errorf("checking existing agent definitions for surface auth defaults: %w", err)
	}
	hasExistingInstallData := instances.SurfaceAuthDefaultIsPassword(len(storedAgents) > 0, hasStoredSettings, len(definitions.Items) > 0)
	if err := startupRetry(ctx, "initializing surface auth default", func(ctx context.Context) error {
		return agentSettings.EnsureSurfaceAuthDefault(ctx, hasExistingInstallData)
	}); err != nil {
		return fmt.Errorf("initializing surface auth default: %w", err)
	}
	imageRecipes := imagebuilds.NewStore(clientset, storeNamespace)
	startupRetryWarn(ctx, "seeding image recipes", func(ctx context.Context) error {
		return imageRecipes.Seed(ctx)
	})
	if err := startupRetry(ctx, "ensuring image build namespace", func(ctx context.Context) error {
		return imagebuilds.EnsureBuildNamespace(ctx, clientset)
	}); err != nil {
		return fmt.Errorf("ensuring image build namespace: %w", err)
	}
	startupRetryWarn(ctx, "migrating repository owners", func(ctx context.Context) error {
		return agentSettings.MigrateRepositoryOwners(ctx)
	})
	startupRetryWarn(ctx, "migrating sandbox settings aliases", func(ctx context.Context) error {
		return agentSettings.MigrateSandboxSettingsAliases(ctx)
	})
	startupRetryWarn(ctx, "migrating registry settings aliases", func(ctx context.Context) error {
		return agentSettings.MigrateRegistrySettingsAliases(ctx)
	})
	startupRetryWarn(ctx, "migrating legacy browser image", func(ctx context.Context) error {
		return agentSettings.MigrateLegacyBrowserImage(ctx)
	})
	startupRetryWarn(ctx, "migrating legacy code-server image", func(ctx context.Context) error {
		return agentSettings.MigrateLegacyCodeServerImage(ctx)
	})
	// Fleet-wide defaults that are inherently cluster-specific, so they
	// come from the agenthive chart's instanceDefaults (see
	// charts/agenthive/templates/deployment.yaml) rather than being baked
	// in here. Both only apply until an admin saves the corresponding
	// Harness/Settings -> Routing entry.
	agentSettings.SetDefaultToolsImage(os.Getenv("AGENTHIVE_DEFAULT_TOOLS_IMAGE_REPOSITORY"), os.Getenv("AGENTHIVE_DEFAULT_TOOLS_IMAGE_TAG"))
	startupRetryWarn(ctx, "seeding shipped toolbox catalog entries", func(ctx context.Context) error {
		return agentSettings.EnsureShippedToolboxEntries(ctx)
	})
	agentSettings.SetDefaultRuntimeImage(os.Getenv("AGENTHIVE_DEFAULT_RUNTIME_IMAGE_REPOSITORY"), os.Getenv("AGENTHIVE_DEFAULT_RUNTIME_IMAGE_TAG"))
	agentSettings.SetDefaultAgentResourcesJSON(os.Getenv("AGENTHIVE_DEFAULT_AGENT_RESOURCES"))
	cfg := instances.DefaultConfig()
	cfg.ClusterDomain = envOr("AGENTHIVE_CLUSTER_DOMAIN", "cluster.local")
	deliveryMode := os.Getenv("AGENTHIVE_DEFAULT_TOOLS_DELIVERY_MODE")
	if deliveryMode == "" {
		deliveryMode = "copy"
	}
	if deliveryMode != "copy" && deliveryMode != "image-volume" {
		return fmt.Errorf("AGENTHIVE_DEFAULT_TOOLS_DELIVERY_MODE must be copy or image-volume, got %q", deliveryMode)
	}
	cfg.DefaultToolsDeliveryMode = deliveryMode
	cfg.AgentHiveCLIImage = instances.AgentHiveCLIImage{
		Repository: os.Getenv("AGENTHIVE_SELF_IMAGE_REPOSITORY"),
		Tag:        os.Getenv("AGENTHIVE_SELF_IMAGE_TAG"),
		PullPolicy: os.Getenv("AGENTHIVE_SELF_IMAGE_PULL_POLICY"),
	}
	if raw := os.Getenv("AGENTHIVE_DEFAULT_GATEWAY_PARENT_REFS"); raw != "" {
		if err := json.Unmarshal([]byte(raw), &cfg.GatewayParentRefs); err != nil {
			return fmt.Errorf("parsing AGENTHIVE_DEFAULT_GATEWAY_PARENT_REFS (expected a JSON array of {name, namespace, sectionName}): %w", err)
		}
	}
	// Network policy config (issue #229).
	cfg.AuthMode = string(authMode)
	cfg.NetworkPolicyMode = os.Getenv("AGENTHIVE_NETWORK_POLICY_MODE")
	cfg.AgentHiveNamespace = storeNamespace
	if raw := os.Getenv("AGENTHIVE_NETWORK_POLICY_INGRESS_FROM"); raw != "" {
		if err := json.Unmarshal([]byte(raw), &cfg.IngressFrom); err != nil {
			return fmt.Errorf("parsing AGENTHIVE_NETWORK_POLICY_INGRESS_FROM (expected a JSON array of NetworkPolicyPeer objects): %w", err)
		}
	}
	savedConfigs := instances.NewSavedConfigStore(savedConfigsDir)
	// Give pre-#227 saved configs an ID and the "none:" owner, so the
	// ID-based routes and the UI can reach them. Per-file errors are logged
	// and skipped inside Migrate; nothing here blocks startup.
	if err := savedConfigs.Migrate(context.Background()); err != nil {
		log.Printf("warning: saved config migration errors: %v", err)
	}
	customSkills := instances.NewCustomSkillManager(clientset, storeNamespace)
	provisioner := instances.NewProvisioner(clientset, dyn, restConfig, installer, store, credsManager, agentSettings, savedConfigs, cfg, customSkills)
	caRef := strings.SplitN(os.Getenv("AGENTHIVE_INTERNAL_TLS_CA_FROM"), ":", 2)
	caConfigMap, caSecret := "", ""
	if len(caRef) == 2 {
		if caRef[0] == "configMap" {
			caConfigMap = caRef[1]
		}
		if caRef[0] == "secret" {
			caSecret = caRef[1]
		}
	}
	apiKeyStore := apikeys.NewStore(clientset, storeNamespace)
	provisioner.SetInstanceKeyStore(apiKeyStore)
	// A restore written before this restart now connects its agents
	// (#994): the migrations above ran on the restored data.
	if moved, err := restore.MarkRestarted(context.Background(), clientset, storeNamespace, time.Now()); err != nil {
		log.Printf("restore: %v", err)
	} else if moved {
		log.Printf("restore: AgentHive restarted; connecting the restored agents")
		provisioner.FinishRestoreIfConnected(context.Background())
	}
	// Skipped until a restore has connected its agents (#994).
	if !restoreBlocks(context.Background(), clientset, storeNamespace, "the agent key check") {
		if err := provisioner.SyncInstanceKeys(context.Background()); err != nil {
			log.Printf("warning: checking the agents' API keys: %v", err)
		}
	}
	if strings.EqualFold(os.Getenv("AGENTHIVE_INTERNAL_TLS_ENABLED"), "true") {
		provisioner.SetInternalTLSController(&agenthivetls.Controller{Client: clientset, Dynamic: dyn, Namespace: storeNamespace, Service: envOr("AGENTHIVE_SERVICE_NAME", "agenthive"), ClusterDomain: envOr("AGENTHIVE_CLUSTER_DOMAIN", "cluster.local"), Enabled: true, CertManagerEnabled: strings.EqualFold(os.Getenv("AGENTHIVE_INTERNAL_TLS_CERT_MANAGER"), "true"), CAConfigMap: caConfigMap, CASecret: caSecret, CAKey: os.Getenv("AGENTHIVE_INTERNAL_TLS_CA_KEY")})
	}

	// The AgentInstance controller (issue #140): applies what the API
	// saves. Leader-elected, so a second replica (or a local `go run`
	// against the same cluster) never applies the same change twice --
	// but only the leader's API requests complete; see docs/development.md.
	var mgr ctrl.Manager
	if err := startupRetry(ctx, "creating the controller manager", func(context.Context) error {
		mgr, err = newControllerManager(restConfig, storeNamespace)
		return err
	}); err != nil {
		return err
	}
	if strings.EqualFold(os.Getenv("AGENTHIVE_EGRESS_PROXY_ENABLED"), "true") {
		proxyService, domain := egressproxyapi.Name, envOr("AGENTHIVE_CLUSTER_DOMAIN", "cluster.local")
		if err := startupRetry(ctx, "ensuring egress proxy credentials", func(context.Context) error {
			_, ensureErr := agenthivetls.EnsureEgressProxySecret(ctx, clientset, storeNamespace, proxyService, domain, time.Now())
			return ensureErr
		}); err != nil {
			return fmt.Errorf("ensuring egress proxy credentials: %w", err)
		}
		if err := mgr.Add(egressproxyclient.Runnable{Kubernetes: clientset, Namespace: storeNamespace, Domain: domain, Logger: slog.Default()}); err != nil {
			return fmt.Errorf("adding egress proxy snapshot publisher: %w", err)
		}
		go func() {
			ticker := time.NewTicker(5 * time.Minute)
			defer ticker.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
					if _, err := agenthivetls.EnsureEgressProxySecret(ctx, clientset, storeNamespace, proxyService, domain, time.Now()); err != nil {
						log.Printf("egress proxy credential renewal failed: %v", err)
					}
				}
			}
		}()
	}
	var liveStateCache cache.Cache
	if err := startupRetry(ctx, "creating live-state cache", func(context.Context) error {
		liveStateCache, err = addLiveStateCache(mgr, provisioner)
		return err
	}); err != nil {
		return err
	}
	// Seed built-in AgentCapability objects before the controller starts.
	// Seed built-in capabilities before the controller starts. Uses a non-caching client
	// since the manager's cache hasn't started yet.
	var seedClient crtlClient.Client
	if err := startupRetry(ctx, "creating seed client", func(context.Context) error {
		seedClient, err = crtlClient.New(restConfig, crtlClient.Options{Scheme: mgr.GetScheme()})
		return err
	}); err != nil {
		return fmt.Errorf("creating seed client: %w", err)
	}
	if err := startupRetry(ctx, "seeding capabilities", func(ctx context.Context) error {
		return capabilityseeds.SeedCapabilities(ctx, seedClient, storeNamespace)
	}); err != nil {
		return fmt.Errorf("seeding capabilities: %w", err)
	}
	if err := startupRetry(ctx, "seeding egress presets", func(ctx context.Context) error {
		return egresspresetseeds.Seed(ctx, seedClient, storeNamespace)
	}); err != nil {
		return fmt.Errorf("seeding egress presets: %w", err)
	}
	startupRetryWarn(ctx, "dropping matching core skill overrides", func(ctx context.Context) error {
		return agentSettings.DropMatchingHarnessSkillOverrides(ctx)
	})
	// Runtime reads use the manager cache; the direct client above remains
	// dedicated to seed writes before the cache starts.
	provisioner.SetDefinitionClient(mgr.GetClient(), storeNamespace)
	agentSettings.SetDefinitionClient(mgr.GetClient())
	startupRetryWarn(ctx, "seeding chart agent resource defaults", func(ctx context.Context) error {
		return agentSettings.SeedAgentDefinitionResources(ctx)
	})
	if err := agentseeds.SetupValidator(mgr); err != nil {
		return fmt.Errorf("setting up the AgentDefinition validator: %w", err)
	}
	if err := agentseeds.SetupFinalizer(mgr, storeNamespace); err != nil {
		return fmt.Errorf("setting up the AgentDefinition finalizer: %w", err)
	}
	// Migrate any saved Harness skill overrides into the AgentCapability CRs.
	if err := startupRetry(ctx, "migrating harness skill overrides", func(ctx context.Context) error {
		return capabilityseeds.MigrateHarnessSkillOverrides(ctx, seedClient, storeNamespace, agentSettings)
	}); err != nil {
		return fmt.Errorf("migrating harness skill overrides: %w", err)
	}
	if err := capabilityseeds.SetupValidator(mgr); err != nil {
		return fmt.Errorf("setting up the AgentCapability validator: %w", err)
	}
	if err := capabilityseeds.SetupFinalizer(mgr, storeNamespace); err != nil {
		return fmt.Errorf("setting up the AgentCapability finalizer: %w", err)
	}
	if err := provisioner.SetupController(mgr); err != nil {
		return fmt.Errorf("setting up the AgentInstance controller: %w", err)
	}
	if err := provisioner.SetupAgentRunController(mgr); err != nil {
		return fmt.Errorf("setting up the AgentRun controller: %w", err)
	}

	// Ensure the proxy token signing key Secret exists (created on first
	// start, re-read on subsequent starts) so tokens survive restarts.
	var proxyTokenKey []byte
	if err := startupRetry(ctx, "ensuring proxy token signing key", func(ctx context.Context) error {
		proxyTokenKey, err = ensureProxyTokenKey(ctx, clientset, storeNamespace)
		return err
	}); err != nil {
		return fmt.Errorf("ensuring proxy token signing key: %w", err)
	}

	chatEnabled := strings.EqualFold(os.Getenv("AGENTHIVE_CHAT_ENABLED"), "true")
	if chatEnabled {
		service, domain := "agenthive-chat", envOr("AGENTHIVE_CLUSTER_DOMAIN", "cluster.local")
		if _, err := agenthivetls.EnsureChatSecret(ctx, clientset, storeNamespace, service, domain, time.Now()); err != nil {
			log.Printf("chat service credentials unavailable: %v", err)
		}
		go func() {
			ticker := time.NewTicker(5 * time.Minute)
			defer ticker.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
					if _, err := agenthivetls.EnsureChatSecret(ctx, clientset, storeNamespace, service, domain, time.Now()); err != nil {
						log.Printf("chat service credential renewal failed: %v", err)
					}
				}
			}
		}()
	}
	srv, err := apiserver.New(provisioner, credsManager, agentSettings, imageRecipes, customSkills, webDir, proxyTokenKey, docsDir)
	if err != nil {
		return err
	}
	srv.SetChatEnabled(chatEnabled)
	srv.SetEgressProxyStatusClient(clientset, storeNamespace)
	srv.SetTelegramSecretClient(clientset, storeNamespace)
	teamStore := srv.SetTeamsClient(mgr.GetClient(), mgr.GetAPIReader(), storeNamespace)
	if chatEnabled {
		base := fmt.Sprintf("https://agenthive-chat.%s.svc.%s:8443", storeNamespace, envOr("AGENTHIVE_CLUSTER_DOMAIN", "cluster.local"))
		chat := chatclient.NewRefreshing(base, func() (string, []byte, error) {
			sec, e := clientset.CoreV1().Secrets(storeNamespace).Get(ctx, agenthivetls.ChatSecretName, metav1.GetOptions{})
			if e != nil {
				return "", nil, e
			}
			return string(sec.Data["secret"]), sec.Data["ca.crt"], nil
		})
		srv.SetChat(chat)
		if authMode != apiserver.AuthModeNone {
			srv.SetAgentTeams(teamStore, chat)
		}
		if err := mgr.Add(apiserver.ChatSyncRunnable{Server: srv}); err != nil {
			return fmt.Errorf("register chat sync: %w", err)
		}
		if err := mgr.Add(chatDeliveryRunnable{server: srv}); err != nil {
			return fmt.Errorf("register chat delivery worker: %w", err)
		}
	}
	srv.SetWebhookPublicHost(os.Getenv("AGENTHIVE_WEBHOOK_PUBLIC_HOST"))
	srv.SetSurfacePublicURL(os.Getenv("AGENTHIVE_PUBLIC_URL"))
	metricsEnabled := strings.EqualFold(os.Getenv("AGENTHIVE_METRICS_ENABLED"), "true")
	metricsInterval := time.Minute
	if raw := os.Getenv("AGENTHIVE_METRICS_INTERVAL"); raw != "" {
		metricsInterval, err = time.ParseDuration(raw)
		if err != nil || metricsInterval < time.Minute {
			return fmt.Errorf("AGENTHIVE_METRICS_INTERVAL must be a duration of at least 1m")
		}
	}
	metricsService := &metrics.Service{Enabled: metricsEnabled, Source: envOr("AGENTHIVE_METRICS_SOURCE", "metrics-server"), Interval: metricsInterval, Store: metrics.Store{Dir: envOr("AGENTHIVE_METRICS_DIR", "/var/lib/agenthive/metrics")}}
	srv.SetMetricsService(metricsService)
	srv.SetDefinitionClient(mgr.GetClient(), storeNamespace)
	srv.SetTemplateClient(mgr.GetClient(), storeNamespace)
	srv.SetWebhookStatusReader(mgr.GetAPIReader())
	srv.SetAgentDefinitionsReady(false)
	provisioner.SetInstanceKeyAudit(func(ctx context.Context, action string, spec instances.StoredSpec, keyID, actor string, auditErr error) {
		status := http.StatusAccepted
		if auditErr != nil {
			status = http.StatusInternalServerError
		}
		rec := apiserver.AuditRecord{Action: "instance-key:" + action, Status: status}
		rec.Actor.Subject, rec.Actor.Role, rec.Actor.Via = actor, "user", "internal"
		if rec.Actor.Subject == "" {
			rec.Actor.Subject, rec.Actor.Role = "system:controller", "system"
		}
		rec.Target.Kind, rec.Target.ID, rec.Target.Owner = "api-key", keyID, spec.Owner
		srv.AuditLogger().Log(rec)
	})
	srv.SetCapabilityClient(mgr.GetClient())
	provisioner.SetCapabilityClient(mgr.GetClient(), storeNamespace)
	provisioner.SetWorkloadClient(mgr.GetClient())
	if err := mgr.Add(workspaceReaperRunnable{provisioner: provisioner}); err != nil {
		return fmt.Errorf("registering workspace reaper: %w", err)
	}
	if err := mgr.Add(childCleanupRunnable{provisioner: provisioner, audit: srv.AuditLogger(), client: mgr.GetClient(), namespace: storeNamespace, restoreActive: func(ctx context.Context) bool {
		return restoreBlocks(ctx, clientset, storeNamespace, "child and webhook agent cleanup")
	}}); err != nil {
		return fmt.Errorf("registering child cleanup sweep: %w", err)
	}
	srv.SetKnownUsers(apiserver.NewKnownUsers(clientset, storeNamespace))

	// Signal context was created before the first API call (above),
	// so SIGTERM during startup cancels the retry loop and exits
	// quickly. It is reused here for the goroutines below.
	go srv.ImageBuildService().RunReconciler(ctx)

	// Wire auth mode.
	if authMode == apiserver.AuthModeLocal || (authMode == apiserver.AuthModeOIDC && localEnabled) {
		// Ensure the session signing key Secret exists.
		var sessionKey []byte
		if err := startupRetry(ctx, "ensuring session signing key", func(ctx context.Context) error {
			sessionKey, err = ensureSessionKey(ctx, clientset, storeNamespace)
			return err
		}); err != nil {
			return fmt.Errorf("ensuring session signing key: %w", err)
		}

		// Ensure the users Secret exists (create with initial admin if not).
		usersSecret := envOr("AGENTHIVE_LOCAL_USERS_SECRET", "agenthive-local-users")
		adminUsersRaw := envOr("AGENTHIVE_LOCAL_ADMIN_USERS", "admin")
		adminUsers := strings.Split(adminUsersRaw, ",")
		for i := range adminUsers {
			adminUsers[i] = strings.TrimSpace(adminUsers[i])
		}

		if err := startupRetry(ctx, "ensuring users Secret", func(ctx context.Context) error {
			return ensureUsersSecret(ctx, clientset, storeNamespace, usersSecret, adminUsers)
		}); err != nil {
			return fmt.Errorf("ensuring users Secret: %w", err)
		}

		la := apiserver.NewLocalAuthenticator(clientset, storeNamespace, usersSecret, adminUsers, sessionKey, srv.AuditLogger())
		srv.SetLocalAuth(la)
		la.Start(ctx)

		// Wire API key auth (local/proxy/oidc).
		if authMode == apiserver.AuthModeLocal {
			srv.SetAPIKeyAuth(apiKeyStore, adminUsers)
		}
	}
	if authMode == apiserver.AuthModeProxy {
		var adminUsers []string
		// (issue #1330) wireProxyAuth can fail on the K8s API (sharedSecret
		// reads a Secret) or on the identity provider (jwt does OIDC
		// discovery). Retrying is safe: temporary network errors succeed on
		// retry, and real errors (bad config, cert failures) are not
		// retried by isTemporaryError. OIDC mode below does not retry
		// NewOIDCAuthenticator — it fails at once.
		if err := startupRetry(ctx, "wiring proxy auth", func(context.Context) error {
			// The process context, not the attempt's: the key set keeps
			// it to refresh the identity provider's keys later.
			adminUsers, err = wireProxyAuth(ctx, clientset, storeNamespace, srv)
			return err
		}); err != nil {
			return err
		}

		srv.SetAPIKeyAuth(apiKeyStore, adminUsers)
	} else if authMode == apiserver.AuthModeOIDC {
		var sessionKey []byte
		if err := startupRetry(ctx, "ensuring session signing key", func(ctx context.Context) error {
			sessionKey, err = ensureSessionKey(ctx, clientset, storeNamespace)
			return err
		}); err != nil {
			return fmt.Errorf("ensuring session signing key: %w", err)
		}
		oidcAuth, err := apiserver.NewOIDCAuthenticator(ctx, oidcConfig, sessionKey)
		if err != nil {
			return err
		}
		srv.SetOIDCAuth(oidcAuth)
		srv.SetAPIKeyAuth(apiKeyStore, splitComma(os.Getenv("AGENTHIVE_OIDC_ADMIN_USERS")))
	} else if authMode != apiserver.AuthModeLocal {
		srv.SetAuthMode(authMode)
	}

	// Swap the startup handler for the real one. The listener is already
	// accepting connections; the startup server keeps serving it, but now
	// with the real handler.
	startupHandler.SetHandler(srv.Handler())
	webhookAddr := strings.TrimSpace(os.Getenv("AGENTHIVE_WEBHOOK_LISTEN"))
	var webhookServer *http.Server
	if webhookAddr != "" {
		webhookServer = &http.Server{Addr: webhookAddr, Handler: srv.WebhookHandler(), ReadHeaderTimeout: 10 * time.Second}
	}

	tlsEnabled := strings.EqualFold(os.Getenv("AGENTHIVE_INTERNAL_TLS_ENABLED"), "true")
	var tlsServer *http.Server
	var tlsCertMu sync.RWMutex
	var tlsCert *tls.Certificate
	tlsManager := agenthivetls.Controller{Client: clientset, Dynamic: dyn, Namespace: storeNamespace, Service: envOr("AGENTHIVE_SERVICE_NAME", "agenthive"), ClusterDomain: envOr("AGENTHIVE_CLUSTER_DOMAIN", "cluster.local"), Enabled: tlsEnabled, CertManagerEnabled: strings.EqualFold(os.Getenv("AGENTHIVE_INTERNAL_TLS_CERT_MANAGER"), "true"), CAConfigMap: caConfigMap, CASecret: caSecret, CAKey: os.Getenv("AGENTHIVE_INTERNAL_TLS_CA_KEY"), GracePeriod: rotationPolicy.Grace, RetireAfter: rotationPolicy.Retire, CAValidity: rotationPolicy.CAValidity, RenewBefore: rotationPolicy.RenewBefore, Wake: make(chan struct{}, 1)}
	srv.SetInternalTLSStatus(tlsManager.Status)
	srv.SetInternalTLSRotation(tlsManager.RequestRotation)
	srv.SetInternalTLSRetire(tlsManager.RequestRetire)
	if err := mgr.Add(internalTLSRunnable{controller: tlsManager}); err != nil {
		return fmt.Errorf("registering internal TLS controller: %w", err)
	}
	if tlsEnabled {
		if _, err := agenthivetls.EnsureSecretWithCAValidity(clientset, storeNamespace, tlsManager.Service, tlsManager.ClusterDomain, tlsManager.CAValidity); err != nil {
			log.Printf("internal TLS unavailable at startup; HTTP remains available: %v", err)
		} else if builtIn, err := clientset.CoreV1().Secrets(storeNamespace).Get(ctx, agenthivetls.SecretName, metav1.GetOptions{}); err == nil {
			if _, err := agenthivetls.EnsureActiveSecret(clientset, storeNamespace, builtIn); err != nil {
				log.Printf("internal TLS active certificate unavailable at startup: %v", err)
			}
		}
		refresh := func() {
			sec, err := clientset.CoreV1().Secrets(storeNamespace).Get(ctx, agenthivetls.ActiveSecretName, metav1.GetOptions{})
			if err != nil {
				return
			}
			cert, err := tls.X509KeyPair(sec.Data["tls.crt"], sec.Data["tls.key"])
			if err != nil {
				log.Printf("internal TLS certificate invalid: %v", err)
				return
			}
			tlsCertMu.Lock()
			tlsCert = &cert
			tlsCertMu.Unlock()
		}
		refresh()
		tlsServer = &http.Server{Addr: ":8443", Handler: srv.InternalTLSHandler(), ReadHeaderTimeout: 10 * time.Second, TLSConfig: &tls.Config{MinVersion: tls.VersionTLS12, GetCertificate: func(*tls.ClientHelloInfo) (*tls.Certificate, error) {
			tlsCertMu.RLock()
			defer tlsCertMu.RUnlock()
			if tlsCert == nil {
				return nil, fmt.Errorf("internal TLS certificate unavailable")
			}
			return tlsCert, nil
		}}}
		go func() {
			t := time.NewTicker(time.Minute)
			defer t.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-t.C:
					refresh()
				}
			}
		}()
	}

	mgrErr := make(chan error, 1)
	go func() { mgrErr <- mgr.Start(ctx) }()
	if metricsEnabled {
		discoveryClient, discoveryErr := discovery.NewDiscoveryClientForConfig(restConfig)
		if discoveryErr != nil {
			return fmt.Errorf("creating metrics discovery client: %w", discoveryErr)
		}
		source := &metrics.KubernetesSource{Discovery: discoveryClient, Dynamic: dyn, Cache: liveStateCache}
		go func() {
			if !mgr.GetCache().WaitForCacheSync(ctx) || !liveStateCache.WaitForCacheSync(ctx) {
				return
			}
			metricsService.Run(ctx, source, func() bool { return liveStateCache.WaitForCacheSync(ctx) }, func(ctx context.Context) (map[string]bool, error) {
				// Store.List returns an error on failed reads; cleanup treats that
				// error as unsafe and never interprets an empty failed result as authoritative.
				specs, err := store.List(ctx)
				if err != nil {
					return nil, err
				}
				ids := make(map[string]bool, len(specs))
				for _, spec := range specs {
					ids[spec.ID] = true
				}
				return ids, nil
			})
		}()
	}

	// Check for Cilium CRD and reconcile network policies (issue #229).
	go func() {
		provisioner.CheckCiliumCRD(ctx)
		provisioner.RefreshEgressPresetValidity(ctx)
		if _, _, err := provisioner.NetworkPolicySettings(ctx); err != nil {
			log.Printf("network policy settings startup: %v", err)
		}
		provisioner.ReconcileNetworkPolicies(ctx)
		provisioner.MigrateLegacySandboxBindings(ctx)
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if provisioner.CheckCiliumCRD(ctx) {
					provisioner.RefreshEgressPresetValidity(ctx)
					provisioner.ReconcileAllAgentEgress(ctx)
				} else {
					provisioner.RetryFailedAgentEgress(ctx)
				}
			}
		}
	}()

	go srv.RunSurfaceRouteReconciler(ctx)
	log.Printf("AgentHive %s listening on %s (web dir: %s, store namespace: %s, saved configs: %s)", version.Version, addr, webDir, storeNamespace, savedConfigsDir)
	// startupServer.Serve is already running on the listener in the
	// background (started before the first API call). It keeps serving
	// with the swapped handler and reports failures to errCh.
	if webhookServer != nil {
		go func() {
			log.Printf("AgentHive webhook listener on %s", webhookAddr)
			errCh <- webhookServer.ListenAndServe()
		}()
	}
	surfaceServer := &http.Server{Addr: ":8091", Handler: srv.SurfaceHandler(), ReadHeaderTimeout: 10 * time.Second}
	go func() {
		log.Printf("AgentHive surface listener on :8091")
		errCh <- surfaceServer.ListenAndServe()
	}()
	go func() {
		if err := seedDefinitionsUntilAvailable(ctx, seedClient, storeNamespace); err != nil {
			log.Printf("agent definition seeding stopped: %v", err)
			return
		}
		if !mgr.GetCache().WaitForCacheSync(ctx) {
			log.Printf("agent definition cache did not sync; readiness remains false")
			return
		}
		for {
			if err := agentSettings.MigrateLegacyAgentDefaults(ctx); err == nil {
				srv.SetAgentDefinitionsReady(true)
				return
			} else {
				log.Printf("agent defaults migration failed; retrying in 10s: %v", err)
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(10 * time.Second):
			}
		}
	}()
	if tlsServer != nil {
		go func() {
			log.Printf("AgentHive internal HTTPS listening on :8443")
			if err := tlsServer.ListenAndServeTLS("", ""); err != nil && err != http.ErrServerClosed {
				log.Printf("internal HTTPS listener stopped; HTTP remains available: %v", err)
			}
		}()
	}

	// Finished tasks are captured by the AgentInstance controller, which
	// watches their Jobs (issue #141).

	// Saved-config "Access files" sessions (issue #25): anything left from
	// a previous process has no in-memory session state anymore, so it's
	// removed up front; the reaper then discards idle/expired ones.
	provisioner.CleanupConfigEditors(ctx)
	go provisioner.RunConfigEditorReaper(ctx)

	// Agent backups (#1076): a backup whose stream was lost (an AgentHive
	// restart, say) left its agent stopped; the sweeper starts it again.
	go provisioner.RunBackupSweeper(ctx)

	select {
	case err := <-errCh:
		if err != nil && err != http.ErrServerClosed {
			return err
		}
	case err := <-mgrErr:
		// Includes losing the leader lease: exit, and let the pod
		// restart rather than serve an API nothing applies.
		if ctx.Err() == nil {
			return fmt.Errorf("AgentInstance controller stopped: %w", err)
		}
	case <-ctx.Done():
		log.Println("shutting down")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		httpErr := startupServer.Shutdown(shutdownCtx)
		if tlsServer != nil {
			if err := tlsServer.Shutdown(shutdownCtx); httpErr == nil {
				httpErr = err
			}
		}
		if webhookServer != nil {
			if err := webhookServer.Shutdown(shutdownCtx); httpErr == nil {
				httpErr = err
			}
		}
		if err := surfaceServer.Shutdown(shutdownCtx); httpErr == nil {
			httpErr = err
		}
		waitForManager(mgrErr, managerStopLimit+2*time.Second)
		return httpErr
	}
	return nil
}

// waitForManager lets the controller manager finish its shutdown. It gives up
// the leader lock as its last step: if the process exits before that, the next
// start has to wait until the lock expires.
func waitForManager(stopped <-chan error, limit time.Duration) {
	timer := time.NewTimer(limit)
	defer timer.Stop()
	select {
	case err := <-stopped:
		if err != nil {
			log.Printf("stopping the controller manager: %v", err)
		}
	case <-timer.C:
		log.Printf("the controller manager did not stop within %s; the next start waits for the leader lock", limit)
	}
}

func validateLocalAuthMode(mode apiserver.AuthMode, enabled bool) error {
	if enabled && mode != apiserver.AuthModeOIDC && mode != apiserver.AuthModeLocal {
		return fmt.Errorf("AGENTHIVE_LOCAL_AUTH_ENABLED=true requires AGENTHIVE_AUTH_MODE=oidc or local (got %q)", mode)
	}
	return nil
}

// seedDefinitionsUntilAvailable retries API discovery failures such as a CRD
// that has not been served yet. Five minutes is a log threshold, not a stop.
func seedDefinitionsUntilAvailable(ctx context.Context, c crtlClient.Client, namespace string) error {
	started := time.Now()
	delay := time.Second
	loggedThreshold := false
	for {
		err := agentseeds.SeedDefinitions(ctx, c, namespace)
		if err == nil {
			err = builtintemplates.SeedTemplates(ctx, c, namespace)
		}
		if err == nil {
			return nil
		}
		if time.Since(started) >= 5*time.Minute && !loggedThreshold {
			log.Printf("agent definition seeding has not succeeded after five minutes; continuing retries: %v", err)
			loggedThreshold = true
		} else {
			log.Printf("agent definition seeding will retry: %v", err)
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return fmt.Errorf("seeding agent definitions: %w", ctx.Err())
		case <-timer.C:
		}
		if delay < 30*time.Second {
			delay *= 2
			if delay > 30*time.Second {
				delay = 30 * time.Second
			}
		}
	}
}

// requireCapabilityMigrationMarker prevents schema-pruned records from starting without the v0.6.8 migration marker.
// On a fresh install with zero instances it creates the marker synchronously so the
// chart guard and the startup gate are satisfied before the API server begins serving.
func requireCapabilityMigrationMarker(ctx context.Context, store *instances.Store) error {
	ok, err := store.CapabilityMigrationMarkerValid(ctx)
	if err != nil {
		return err
	}
	if ok {
		return nil
	}
	specs, err := store.List(ctx)
	if err != nil {
		return fmt.Errorf("checking capability migration marker: %w", err)
	}
	if len(specs) > 0 {
		return fmt.Errorf("capability migration marker missing; upgrade to v0.6.8 or later first and let it start once; see the upgrade notes")
	}
	// Fresh install with zero instances — create the marker now.
	if err := store.WriteCapabilityMigrationMarker(ctx, version.Version); err != nil {
		return fmt.Errorf("creating capability migration marker: %w", err)
	}
	return nil
}

// ensureProxyTokenKey creates the agenthive-proxy-token-key Secret in the
// given namespace if it doesn't exist, or reads it if it does. The key
// (32 random bytes) is stored under the key "key" and is used to sign
// proxy tokens for sandboxed terminal/browser iframes. Tokens survive
// AgentHive restarts because the key is persisted in the Secret.
func ensureProxyTokenKey(ctx context.Context, clientset kubernetes.Interface, namespace string) ([]byte, error) {
	const secretName = "agenthive-proxy-token-key"
	sec, err := clientset.CoreV1().Secrets(namespace).Get(ctx, secretName, metav1.GetOptions{})
	if err == nil {
		key := sec.Data["key"]
		if len(key) == 32 {
			return key, nil
		}
		return nil, fmt.Errorf("proxy token key Secret exists but key is %d bytes (expected 32)", len(key))
	}
	if !apierrors.IsNotFound(err) {
		return nil, fmt.Errorf("reading proxy token key Secret: %w", err)
	}
	// Create it.
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, fmt.Errorf("generating proxy token key: %w", err)
	}
	_, err = clientset.CoreV1().Secrets(namespace).Create(ctx, &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      secretName,
			Namespace: namespace,
		},
		// Data, not StringData: the key is raw random bytes, and StringData
		// is a string field that a JSON-encoded request would mangle (any
		// invalid UTF-8 byte becomes U+FFFD), leaving a Secret that no
		// longer matches the key this process signs with.
		Data: map[string][]byte{"key": key},
	}, metav1.CreateOptions{})
	if apierrors.IsAlreadyExists(err) {
		// Race: another replica created it between our Get and Create.
		sec, getErr := clientset.CoreV1().Secrets(namespace).Get(ctx, secretName, metav1.GetOptions{})
		if getErr != nil {
			return nil, fmt.Errorf("reading proxy token key Secret after race: %w", getErr)
		}
		if key := sec.Data["key"]; len(key) == 32 {
			return key, nil
		}
		return nil, fmt.Errorf("proxy token key Secret exists but key is %d bytes (expected 32)", len(sec.Data["key"]))
	}
	if err != nil {
		return nil, fmt.Errorf("creating proxy token key Secret: %w", err)
	}
	return key, nil
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func durationEnv(key string, fallback time.Duration) time.Duration {
	if value := os.Getenv(key); value != "" {
		if parsed, err := time.ParseDuration(value); err == nil && parsed > 0 {
			return parsed
		}
		log.Printf("ignoring invalid %s duration", key)
	}
	return fallback
}

// ensureSessionKey creates the agenthive-session-key Secret in the given
// namespace if it doesn't exist, or reads it if it does. The key (32 random
// bytes) is stored under the key "key" and is used to sign session cookies.
func ensureSessionKey(ctx context.Context, clientset kubernetes.Interface, namespace string) ([]byte, error) {
	const secretName = "agenthive-session-key"
	sec, err := clientset.CoreV1().Secrets(namespace).Get(ctx, secretName, metav1.GetOptions{})
	if err == nil {
		key := sec.Data["key"]
		if len(key) == 32 {
			return key, nil
		}
		return nil, fmt.Errorf("session key Secret exists but key is %d bytes (expected 32)", len(key))
	}
	if !apierrors.IsNotFound(err) {
		return nil, fmt.Errorf("reading session key Secret: %w", err)
	}
	// Create it.
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, fmt.Errorf("generating session key: %w", err)
	}
	_, err = clientset.CoreV1().Secrets(namespace).Create(ctx, &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      secretName,
			Namespace: namespace,
		},
		Data: map[string][]byte{"key": key},
	}, metav1.CreateOptions{})
	if apierrors.IsAlreadyExists(err) {
		sec, getErr := clientset.CoreV1().Secrets(namespace).Get(ctx, secretName, metav1.GetOptions{})
		if getErr != nil {
			return nil, fmt.Errorf("reading session key Secret after race: %w", getErr)
		}
		if key := sec.Data["key"]; len(key) == 32 {
			return key, nil
		}
		return nil, fmt.Errorf("session key Secret exists but key is %d bytes (expected 32)", len(sec.Data["key"]))
	}
	if err != nil {
		return nil, fmt.Errorf("creating session key Secret: %w", err)
	}
	return key, nil
}

// ensureUsersSecret creates the users Secret with a single initial admin user
// if it doesn't exist. Only the first entry of adminUsers is created, with a
// randomly generated password. If the Secret already exists, it is left unchanged.
// After creating the users Secret, it also creates the agenthive-initial-admin
// Secret with the plain password and username (for the admin to retrieve once).
func ensureUsersSecret(ctx context.Context, clientset kubernetes.Interface, namespace, secretName string, adminUsers []string) error {
	if len(adminUsers) == 0 {
		return nil
	}
	firstAdmin := adminUsers[0]

	_, err := clientset.CoreV1().Secrets(namespace).Get(ctx, secretName, metav1.GetOptions{})
	if err == nil {
		// Secret already exists — nothing to do.
		return nil
	}
	if !apierrors.IsNotFound(err) {
		return fmt.Errorf("reading users Secret: %w", err)
	}

	// Generate random password for the initial admin user.
	passwordBytes := make([]byte, 16)
	if _, err := rand.Read(passwordBytes); err != nil {
		return fmt.Errorf("generating admin password: %w", err)
	}
	password := base64.StdEncoding.EncodeToString(passwordBytes)

	// Hash with bcrypt.
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return fmt.Errorf("hashing admin password: %w", err)
	}

	// Build htpasswd content — only the first admin user.
	htpasswd := firstAdmin + ":" + string(hash) + "\n"

	// Create the users Secret.
	_, err = clientset.CoreV1().Secrets(namespace).Create(ctx, &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      secretName,
			Namespace: namespace,
		},
		Data: map[string][]byte{"htpasswd": []byte(htpasswd)},
	}, metav1.CreateOptions{})
	if apierrors.IsAlreadyExists(err) {
		// Race: another replica created it. Nothing to do.
		return nil
	}
	if err != nil {
		return fmt.Errorf("creating users Secret: %w", err)
	}

	// Create the initial-admin Secret with the plain password and username.
	_, err = clientset.CoreV1().Secrets(namespace).Create(ctx, &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "agenthive-initial-admin",
			Namespace: namespace,
		},
		StringData: map[string]string{
			"username": firstAdmin,
			"password": password,
		},
	}, metav1.CreateOptions{})
	if apierrors.IsAlreadyExists(err) {
		// Another replica created it, or admin already retrieved it.
		return nil
	}
	if err != nil {
		log.Printf("warning: could not create initial-admin Secret: %v", err)
		// Non-fatal: the admin can reset their password manually.
	}

	return nil
}

// wireProxyAuth wires the proxy authenticator for auth.mode=proxy.
func oidcConfigFromEnv() (apiserver.OIDCConfig, error) {
	clientSecret := os.Getenv("AGENTHIVE_OIDC_CLIENT_SECRET")
	if secretFile := os.Getenv("AGENTHIVE_OIDC_CLIENT_SECRET_FILE"); secretFile != "" {
		data, err := os.ReadFile(secretFile)
		if err != nil {
			return apiserver.OIDCConfig{}, fmt.Errorf("reading OIDC client secret file: %w", err)
		}
		clientSecret = strings.TrimSpace(string(data))
	}
	config := apiserver.OIDCConfig{
		DisplayName:  os.Getenv("AGENTHIVE_OIDC_DISPLAY_NAME"),
		IssuerURL:    os.Getenv("AGENTHIVE_OIDC_ISSUER_URL"),
		ClientID:     os.Getenv("AGENTHIVE_OIDC_CLIENT_ID"),
		ClientSecret: clientSecret,
		RedirectURL:  os.Getenv("AGENTHIVE_OIDC_REDIRECT_URL"),
		Scopes:       splitComma(envOr("AGENTHIVE_OIDC_SCOPES", "openid,email,profile")),
		SessionTTL:   durationEnv("AGENTHIVE_OIDC_SESSION_TTL", 12*time.Hour),
		Claims: apiserver.ClaimConfig{
			Subject: envOr("AGENTHIVE_OIDC_CLAIMS_SUBJECT", "sub"),
			Email:   envOr("AGENTHIVE_OIDC_CLAIMS_EMAIL", "email"),
			Name:    envOr("AGENTHIVE_OIDC_CLAIMS_NAME", "name"),
			Groups:  envOr("AGENTHIVE_OIDC_CLAIMS_GROUPS", "groups"),
		},
		AdminGroups:         splitComma(os.Getenv("AGENTHIVE_OIDC_ADMIN_GROUPS")),
		AdminUsers:          splitComma(os.Getenv("AGENTHIVE_OIDC_ADMIN_USERS")),
		AllowedGroups:       splitComma(os.Getenv("AGENTHIVE_OIDC_ALLOWED_GROUPS")),
		AllowedEmailDomains: splitComma(os.Getenv("AGENTHIVE_OIDC_ALLOWED_EMAIL_DOMAINS")),
		CABundleFile:        os.Getenv("AGENTHIVE_OIDC_CA_BUNDLE_FILE"),
	}
	if config.IssuerURL == "" || config.ClientID == "" || config.ClientSecret == "" || config.RedirectURL == "" {
		return apiserver.OIDCConfig{}, errors.New("auth.mode=oidc requires AGENTHIVE_OIDC_ISSUER_URL, AGENTHIVE_OIDC_CLIENT_ID, AGENTHIVE_OIDC_CLIENT_SECRET (or AGENTHIVE_OIDC_CLIENT_SECRET_FILE), and AGENTHIVE_OIDC_REDIRECT_URL")
	}
	if _, err := url.ParseRequestURI(config.RedirectURL); err != nil {
		return apiserver.OIDCConfig{}, errors.New("AGENTHIVE_OIDC_REDIRECT_URL must be an absolute URL")
	}
	return config, nil
}

func wireProxyAuth(ctx context.Context, clientset kubernetes.Interface, namespace string, srv *apiserver.Server) ([]string, error) {
	trust := envOr("AGENTHIVE_PROXY_TRUST", "")
	if trust == "" {
		log.Fatal("auth.proxy.trust is required for auth.mode=proxy (set to \"jwt\" or \"sharedSecret\")")
	}

	adminGroupsRaw := envOr("AGENTHIVE_PROXY_ADMIN_GROUPS", "")
	adminUsersRaw := envOr("AGENTHIVE_PROXY_ADMIN_USERS", "")
	adminGroups := splitComma(adminGroupsRaw)
	adminUsers := splitComma(adminUsersRaw)

	if len(adminGroups) == 0 && len(adminUsers) == 0 {
		log.Fatal("auth.mode=proxy with empty adminGroups and adminUsers: nobody would be an admin")
	}

	switch trust {
	case "jwt":
		issuerURL := envOr("AGENTHIVE_PROXY_JWT_ISSUER_URL", "")
		jwksURL := envOr("AGENTHIVE_PROXY_JWT_JWKS_URL", "")
		audience := envOr("AGENTHIVE_PROXY_JWT_AUDIENCE", "")
		header := envOr("AGENTHIVE_PROXY_JWT_HEADER", "Authorization")

		if issuerURL == "" && jwksURL == "" {
			log.Fatal("one of auth.proxy.jwt.issuerURL or auth.proxy.jwt.jwksURL is required")
		}
		if audience == "" {
			log.Fatal("auth.proxy.jwt.audience is required")
		}

		claims := apiserver.ClaimConfig{
			Subject: envOr("AGENTHIVE_PROXY_JWT_CLAIMS_SUBJECT", "sub"),
			Email:   envOr("AGENTHIVE_PROXY_JWT_CLAIMS_EMAIL", "email"),
			Name:    envOr("AGENTHIVE_PROXY_JWT_CLAIMS_NAME", "name"),
			Groups:  envOr("AGENTHIVE_PROXY_JWT_CLAIMS_GROUPS", "groups"),
		}

		jwtAuth, err := apiserver.NewJWTAuthenticator(ctx, issuerURL, jwksURL, audience, header, claims, adminGroups, adminUsers)
		if err != nil {
			return nil, fmt.Errorf("creating JWT authenticator: %w", err)
		}
		srv.SetProxyAuth(jwtAuth)
		apiserver.SetStripExtraHeaders(jwtAuth.GetStrippedHeaders())

	case "sharedSecret":
		secretName := envOr("AGENTHIVE_PROXY_SHARED_SECRET_EXISTING_SECRET", "agenthive-proxy-secret")
		authHeader := envOr("AGENTHIVE_PROXY_SHARED_SECRET_HEADER", "X-AgentHive-Proxy-Auth")
		userHeader := envOr("AGENTHIVE_PROXY_SHARED_SECRET_USER_HEADER", "Remote-User")
		emailHeader := envOr("AGENTHIVE_PROXY_SHARED_SECRET_EMAIL_HEADER", "Remote-Email")
		groupsHeader := envOr("AGENTHIVE_PROXY_SHARED_SECRET_GROUPS_HEADER", "Remote-Groups")

		secret, err := readSecretValue(ctx, clientset, namespace, secretName, "secret")
		if err != nil {
			return nil, fmt.Errorf("reading shared secret: %w", err)
		}

		ssAuth := apiserver.NewSharedSecretAuthenticator(secret, authHeader, userHeader, emailHeader, groupsHeader, adminGroups, adminUsers)
		srv.SetProxyAuth(ssAuth)
		apiserver.SetStripExtraHeaders(ssAuth.GetStrippedHeaders())

	default:
		return nil, fmt.Errorf("auth.proxy.trust=%q is not valid (must be \"jwt\" or \"sharedSecret\")", trust)
	}

	return adminUsers, nil
}

func readSecretValue(ctx context.Context, clientset kubernetes.Interface, namespace, secretName, key string) ([]byte, error) {
	sec, err := clientset.CoreV1().Secrets(namespace).Get(ctx, secretName, metav1.GetOptions{})
	if err != nil {
		return nil, fmt.Errorf("reading Secret %s/%s: %w", namespace, secretName, err)
	}
	val := sec.Data[key]
	if len(val) == 0 {
		return nil, fmt.Errorf("Secret %s/%s has no key %q", namespace, secretName, key)
	}
	return val, nil
}

func splitComma(s string) []string {
	if s == "" {
		return nil
	}
	parts := strings.Split(s, ",")
	result := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			result = append(result, p)
		}
	}
	return result
}
