package apiserver

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/actor"
	"github.com/vadimzharov/agenthive/internal/credentials"
	"github.com/vadimzharov/agenthive/internal/instances"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	fakeclient "sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestAdminOwnedPullCredential(t *testing.T) {
	s := newTestServer(t)
	s.creds = credentials.NewManager(s.k8s, testNS)
	s.authMode = AuthModeLocal
	s.configuredAdminUsers = []string{"admin"}
	admin := withIdentity(actor.With(context.Background(), "local:admin"), Identity{Subject: "local:admin"}, "admin")
	user := withIdentity(actor.With(context.Background(), "local:alice"), Identity{Subject: "local:alice"}, "user")
	create := func(ctx context.Context, name string, kind credentials.Kind) string {
		t.Helper()
		req := credentials.CreateRequest{Name: name, Kind: kind}
		if kind == credentials.KindRegistry {
			req.RegistryServer = "registry.example"
			req.RegistryUsername = "user"
			req.RegistryPassword = "test-value"
		}
		if kind == credentials.KindEnv {
			req.EnvValues = map[string]string{"TOKEN": "test-value"}
		}
		cred, err := s.creds.Create(ctx, req)
		if err != nil {
			t.Fatal(err)
		}
		return cred.ID
	}
	registryAdmin := create(admin, "admin-registry", credentials.KindRegistry)
	registryUser := create(user, "user-registry", credentials.KindRegistry)
	noneRegistry := create(context.Background(), "none-registry", credentials.KindRegistry)
	nonRegistry := create(admin, "admin-env", credentials.KindEnv)
	if err := s.adminOwnedPullCredential(user, "missing-id"); err == nil {
		t.Fatal("missing ID accepted")
	}
	if err := s.adminOwnedPullCredential(admin, nonRegistry); err == nil {
		t.Fatal("non-registry credential accepted")
	}
	if err := s.adminOwnedPullCredential(admin, registryUser); err == nil {
		t.Fatal("regular user's credential accepted")
	}
	if err := s.adminOwnedPullCredential(admin, registryAdmin); err != nil {
		t.Fatalf("configured admin credential rejected: %v", err)
	}
	if err := s.adminOwnedPullCredential(admin, noneRegistry); err != nil {
		t.Fatalf("none-owned credential rejected: %v", err)
	}
	if err := s.adminOwnedPullCredential(user, registryUser); err == nil {
		t.Fatal("regular user's own credential accepted")
	}
}

func TestAdminOwnedPullCredentialProxyEmailAndSubject(t *testing.T) {
	s := newTestServer(t)
	s.creds = credentials.NewManager(s.k8s, testNS)
	s.authMode = AuthModeProxy
	s.knownUsers = NewKnownUsers(s.k8s, testNS)
	if err := s.knownUsers.write(context.Background(), KnownUser{Subject: "jwt:issuer#jwt-admin", Email: "admin@example.com"}); err != nil {
		t.Fatal(err)
	}
	s.configuredAdminUsers = []string{"admin@example.com", "proxy-admin"}
	adminCtx := withIdentity(actor.With(context.Background(), "local:admin"), Identity{Subject: "local:admin"}, "admin")
	create := func(owner, name string) string {
		t.Helper()
		ctx := actor.With(context.Background(), owner)
		cred, err := s.creds.Create(ctx, credentials.CreateRequest{Name: name, Kind: credentials.KindRegistry, RegistryServer: "registry.example", RegistryUsername: "user", RegistryPassword: "value"})
		if err != nil {
			t.Fatal(err)
		}
		return cred.ID
	}
	for _, tc := range []struct{ owner, name string }{{"jwt:issuer#jwt-admin", "jwt-owner"}, {"proxy:proxy-admin", "proxy-owner"}} {
		if err := s.adminOwnedPullCredential(adminCtx, create(tc.owner, tc.name)); err != nil {
			t.Errorf("owner %s rejected: %v", tc.owner, err)
		}
	}
}

func TestAdminOwnedPullCredentialCombinedOwnerPrefixes(t *testing.T) {
	s := newTestServer(t)
	s.creds = credentials.NewManager(s.k8s, testNS)
	s.authMode = AuthModeOIDC
	s.localAuth = NewLocalAuthenticator(nil, testNS, "users", []string{"admin"}, []byte("test-session-key-must-be-32-bytes!!"), nil)
	s.localAuth.parseAndStore(&corev1.Secret{Data: map[string][]byte{"htpasswd": []byte("admin:$2b$12$abcdefghijklmnopqrstuv1234567890123456789012345678901")}})
	s.oidcAuth = &OIDCAuthenticator{config: OIDCConfig{IssuerURL: "https://issuer.example"}}
	s.configuredAdminUsers = []string{"oidc-admin"}
	adminCtx := withIdentity(actor.With(context.Background(), "jwt:https://issuer.example#oidc-admin"), Identity{Subject: "jwt:https://issuer.example#oidc-admin"}, "admin")
	create := func(owner, name string) string {
		t.Helper()
		cred, err := s.creds.Create(actor.With(context.Background(), owner), credentials.CreateRequest{Name: name, Kind: credentials.KindRegistry, RegistryServer: "registry.example", RegistryUsername: "user", RegistryPassword: "value"})
		if err != nil {
			t.Fatal(err)
		}
		return cred.ID
	}
	localID := create("local:admin", "local-owned")
	oidcID := create("jwt:https://issuer.example#oidc-admin", "oidc-owned")
	for _, id := range []string{localID, oidcID} {
		if err := s.adminOwnedPullCredential(adminCtx, id); err != nil {
			t.Errorf("admin-owned credential %s rejected: %v", id, err)
		}
	}
	if err := s.adminOwnedPullCredential(adminCtx, create("local:alice", "local-user-owned")); err == nil {
		t.Fatal("regular local user's credential accepted")
	}
}

func TestAdminOwnedPullCredentialGroupOnlyAdminCanUseOwnCredential(t *testing.T) {
	s := newTestServer(t)
	s.creds = credentials.NewManager(s.k8s, testNS)
	s.authMode = AuthModeProxy
	// The caller receives admin through a group, so neither owner is
	// resolvable from configuredAdminUsers. The request actor still identifies
	// which credential is the caller's own.
	s.configuredAdminUsers = nil
	groupAdmin := withIdentity(actor.With(context.Background(), "proxy:group-admin"), Identity{Subject: "proxy:group-admin"}, "admin")
	create := func(owner, name string) string {
		t.Helper()
		cred, err := s.creds.Create(actor.With(context.Background(), owner), credentials.CreateRequest{
			Name: name, Kind: credentials.KindRegistry, RegistryServer: "registry.example",
			RegistryUsername: "user", RegistryPassword: "value",
		})
		if err != nil {
			t.Fatal(err)
		}
		return cred.ID
	}
	own := create("proxy:group-admin", "own-registry")
	other := create("proxy:another-group-admin", "other-registry")
	if err := s.adminOwnedPullCredential(groupAdmin, own); err != nil {
		t.Fatalf("group-only admin's own credential rejected: %v", err)
	}
	if err := s.adminOwnedPullCredential(groupAdmin, other); err == nil {
		t.Fatal("another group-only admin's credential accepted")
	}
}

func TestPullCredentialWriteHandlersRejectMissingCredential(t *testing.T) {
	s := newTestServer(t)
	s.creds = credentials.NewManager(s.k8s, testNS)
	s.agentSettings = instances.NewAgentSettingsStore(s.k8s, testNS)
	ctx := withIdentity(actor.With(context.Background(), "local:admin"), Identity{Subject: "local:admin"}, "admin")
	cases := []struct {
		name, path, body string
		handler          http.HandlerFunc
	}{
		{"toolbox catalog", "/api/settings/harness-tool-images", `[{"name":"custom","repository":"image","tag":"v1","pullCredential":"missing-id","isDefault":true}]`, s.handleSetHarnessToolImages},
		{"runtime image", "/api/settings/harness-runtime-image", `{"repository":"image","tag":"v1","pullCredential":"missing-id"}`, s.handleSetHarnessRuntimeImage},
		{"capability images", "/api/settings/harness-capability-images", `{"buildkitPullCredential":"missing-id"}`, s.handleSetHarnessCapabilityImages},
		{"definition validate", "/api/agent-definitions/validate", `{"metadata":{"name":"custom"},"spec":{"install":{"pullCredential":"missing-id"}}}`, s.handleValidateAgentDefinition},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPut, tc.path, strings.NewReader(tc.body)).WithContext(ctx)
			if tc.name == "definition validate" {
				req.Method = http.MethodPost
			}
			w := httptest.NewRecorder()
			tc.handler(w, req)
			if w.Code != http.StatusBadRequest {
				t.Fatalf("status %d, body %s", w.Code, w.Body.String())
			}
		})
	}
}

func TestDeleteCredentialRefusedForSettingsAndDefinitionReferences(t *testing.T) {
	s := newCatalogTestServer(t)
	s.creds = credentials.NewManager(s.k8s, testNS)
	s.authMode = AuthModeLocal
	adminCtx := withIdentity(actor.With(context.Background(), "local:admin"), Identity{Subject: "local:admin"}, "admin")
	cred, err := s.creds.Create(adminCtx, credentials.CreateRequest{Name: "pull", Kind: credentials.KindRegistry, RegistryServer: "registry.example", RegistryUsername: "user", RegistryPassword: "value"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.agentSettings.SetRuntimeImage(context.Background(), instances.RuntimeImage{Repository: "runtime", Tag: "v1", PullCredential: cred.ID}); err != nil {
		t.Fatal(err)
	}
	checkConflict := func(label, reference string) {
		t.Helper()
		req := httptest.NewRequest(http.MethodDelete, "/api/credentials/"+cred.ID, nil).WithContext(adminCtx)
		req.SetPathValue("id", cred.ID)
		w := httptest.NewRecorder()
		s.handleDeleteCredential(w, req)
		if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), reference) {
			t.Fatalf("%s delete = %d %s", label, w.Code, w.Body.String())
		}
	}
	checkConflict("settings", "agent-runtime")
	if err := s.agentSettings.SetRuntimeImage(context.Background(), instances.RuntimeImage{Repository: "runtime", Tag: "v1"}); err != nil {
		t.Fatal(err)
	}
	scheme := runtime.NewScheme()
	_ = clientgoscheme.AddToScheme(scheme)
	_ = v1alpha1.AddToScheme(scheme)
	def := &v1alpha1.AgentDefinition{ObjectMeta: metav1.ObjectMeta{Name: "custom", Namespace: testNS}, Spec: v1alpha1.AgentDefinitionSpec{Install: v1alpha1.AgentInstallSpec{PullCredential: cred.ID}}}
	c := fakeclient.NewClientBuilder().WithScheme(scheme).WithObjects(def).Build()
	s.SetDefinitionClient(c)
	checkConflict("AgentDefinition", "AgentDefinition")
}

func TestCredentialUsageConflictMessageShapes(t *testing.T) {
	tests := []struct {
		name     string
		agents   []string
		settings []string
		want     string
	}{
		{name: "agents only", agents: []string{"alpha"}, want: "used by agents: alpha"},
		{name: "settings only", settings: []string{"agent-runtime"}, want: "used by settings: agent-runtime"},
		{name: "both", agents: []string{"alpha"}, settings: []string{"agent-runtime"}, want: "used by agents: alpha; used by settings: agent-runtime"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := credentialUsageConflictMessage(tt.agents, tt.settings); got != tt.want {
				t.Fatalf("credentialUsageConflictMessage() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestPullCandidatesAreAdminOnlyAndRegistryOnly(t *testing.T) {
	s := newCatalogTestServer(t)
	s.creds = credentials.NewManager(s.k8s, testNS)
	s.authMode = AuthModeLocal
	s.configuredAdminUsers = []string{"admin"}
	adminCtx := withIdentity(actor.With(context.Background(), "local:admin"), Identity{Subject: "local:admin"}, "admin")
	registry, err := s.creds.Create(adminCtx, credentials.CreateRequest{Name: "registry", Kind: credentials.KindRegistry, RegistryServer: "registry.example", RegistryUsername: "user", RegistryPassword: "value"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.creds.Create(adminCtx, credentials.CreateRequest{Name: "env", Kind: credentials.KindEnv, EnvValues: map[string]string{"TOKEN": "value"}}); err != nil {
		t.Fatal(err)
	}
	call := func(ctx context.Context) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/api/credentials?pullCandidates=true", nil).WithContext(ctx)
		w := httptest.NewRecorder()
		s.handleListCredentials(w, req)
		return w
	}
	userCtx := withIdentity(actor.With(context.Background(), "local:user"), Identity{Subject: "local:user"}, "user")
	if got := call(userCtx); got.Code != http.StatusForbidden {
		t.Fatalf("regular pullCandidates = %d: %s", got.Code, got.Body.String())
	}
	got := call(adminCtx)
	if got.Code != http.StatusOK || !strings.Contains(got.Body.String(), registry.ID) || strings.Contains(got.Body.String(), `"name":"env"`) {
		t.Fatalf("admin pullCandidates = %d: %s", got.Code, got.Body.String())
	}
}

func TestCapabilityImagePullCredentialSettingsRoundTripAndStableEdit(t *testing.T) {
	s := newCatalogTestServer(t)
	s.creds = credentials.NewManager(s.k8s, testNS)
	s.authMode = AuthModeLocal
	s.configuredAdminUsers = []string{"admin"}
	adminCtx := withIdentity(actor.With(context.Background(), "local:admin"), Identity{Subject: "local:admin"}, "admin")
	cred, err := s.creds.Create(adminCtx, credentials.CreateRequest{Name: "pull-images", Kind: credentials.KindRegistry, RegistryServer: "registry.example", RegistryUsername: "user", RegistryPassword: "value"})
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPut, "/api/settings/harness-capability-images", strings.NewReader(`{"buildkitPullCredential":"`+cred.ID+`","registryPullCredential":"`+cred.ID+`","codeServerPullCredential":"`+cred.ID+`","browserPullCredential":"`+cred.ID+`","browserHeadlessPullCredential":"`+cred.ID+`"}`)).WithContext(adminCtx)
	w := httptest.NewRecorder()
	s.handleSetHarnessCapabilityImages(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("capability image PUT = %d: %s", w.Code, w.Body.String())
	}
	got, err := s.agentSettings.GetHarnessCapabilityImages(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, got string }{{"buildkit", got.BuildkitPullCredential}, {"registry", got.RegistryPullCredential}, {"code-server", got.CodeServerPullCredential}, {"browser", got.BrowserPullCredential}, {"browser-headless", got.BrowserHeadlessPullCredential}} {
		if tc.got != cred.ID {
			t.Errorf("%s pull credential = %q, want %q", tc.name, tc.got, cred.ID)
		}
	}
	usage, err := s.credentialReferenceUsage(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(usage.Credentials[cred.ID]) != 5 {
		t.Fatalf("references = %v, want one per five images", usage.Credentials[cred.ID])
	}
	// An unrelated Harness save re-sends existing IDs. It remains valid even
	// if the credential's owner is no longer in the configured admin list.
	s.configuredAdminUsers = nil
	req = httptest.NewRequest(http.MethodPut, "/api/settings/harness-capability-images", strings.NewReader(`{"buildkitPullCredential":"`+cred.ID+`","registryPullCredential":"`+cred.ID+`","codeServerPullCredential":"`+cred.ID+`","browserPullCredential":"`+cred.ID+`","browserHeadlessPullCredential":"`+cred.ID+`","browserTag":"v2"}`)).WithContext(adminCtx)
	w = httptest.NewRecorder()
	s.handleSetHarnessCapabilityImages(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("unchanged references edit = %d: %s", w.Code, w.Body.String())
	}
}
