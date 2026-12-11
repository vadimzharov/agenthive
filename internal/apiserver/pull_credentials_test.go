package apiserver

import (
	"context"
	"testing"

	"github.com/vadimzharov/agenthive/internal/actor"
	"github.com/vadimzharov/agenthive/internal/credentials"
)

func TestAdminOwnedPullCredential(t *testing.T) {
	s := newTestServer(t)
	s.creds = credentials.NewManager(s.k8s, testNS)
	s.authMode = AuthModeLocal
	s.configuredAdminUsers = []string{"admin"}
	admin := actor.WithRole(actor.With(context.Background(), "local:admin"), "admin")
	user := actor.WithRole(actor.With(context.Background(), "local:alice"), "user")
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
	if err := s.adminOwnedPullCredential(user, registryUser); err != nil {
		t.Fatalf("caller's own credential rejected: %v", err)
	}
}
