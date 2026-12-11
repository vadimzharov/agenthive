package apiserver

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/vadimzharov/agenthive/internal/actor"
	"github.com/vadimzharov/agenthive/internal/credentials"
	"github.com/vadimzharov/agenthive/internal/instances"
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
