package instances

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/vadimzharov/agenthive/internal/role"
)

func newGatingTestProvisioner(t *testing.T, settings UserFieldGatingSettings) *Provisioner {
	t.Helper()
	client := fake.NewSimpleClientset(&corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: agentSettingsConfigMapName, Namespace: "agenthive"},
	})
	agentSettings := NewAgentSettingsStore(client, "agenthive")
	ctx := context.Background()
	if err := agentSettings.SetUserFieldGatingSettings(ctx, settings); err != nil {
		t.Fatalf("set gating settings: %v", err)
	}
	// Seed agent defaults so Get() works.
	for _, at := range AllAgentTypes() {
		profile := agentProfiles[at]
		if err := agentSettings.Set(ctx, at, profile.DefaultImageRepository, profile.DefaultImageTag); err != nil {
			t.Fatalf("set agent defaults %s: %v", at, err)
		}
	}
	// Seed tools image.
	agentSettings.SetDefaultToolsImage("ghcr.io/vadimzharov/agent-tools", "v1.0.0")
	// Seed harness catalog.
	if _, _, err := agentSettings.SetHarnessToolImages(ctx, []HarnessToolImage{
		{Name: "tools-1", Repository: "ghcr.io/vadimzharov/agent-tools", Tag: "v1.0.0", IsDefault: true},
		{Name: "tools-2", Repository: "ghcr.io/vadimzharov/agent-tools", Tag: "v2.0.0"},
	}, nil); err != nil {
		t.Fatalf("set harness tool images: %v", err)
	}
	store := NewStore(client, newFakeDynamic(), "agenthive")
	return NewProvisioner(client, nil, nil, nil, store, nil, agentSettings, nil, ProvisionerConfig{}, nil)
}

func userCtx() context.Context {
	return role.With(context.Background(), "user")
}

func adminCtx() context.Context {
	return role.With(context.Background(), "admin")
}

func containsField(fields []string, name string) bool {
	for _, f := range fields {
		if f == name {
			return true
		}
	}
	return false
}

// Capability map fields are the sole source for gated capability requests.
func TestCreateGatingUsesCapabilityMap(t *testing.T) {
	prov := newGatingTestProvisioner(t, UserFieldGatingSettings{})
	for _, capability := range []string{"buildkit", "k8s-sandbox"} {
		req := CreateRequest{Capabilities: map[string]json.RawMessage{capability: json.RawMessage(`{}`)}}
		err := prov.validateCreateGating(userCtx(), req)
		var gated *FieldGatedError
		if !errors.As(err, &gated) || !containsField(gated.Fields, "capabilities."+capability) {
			t.Fatalf("%s gate = %v", capability, err)
		}
	}
}

func TestUpdateGatingUsesCapabilityMap(t *testing.T) {
	prov := newGatingTestProvisioner(t, UserFieldGatingSettings{})
	for _, capability := range []string{"buildkit", "k8s-sandbox"} {
		req := UpdateRequest{Capabilities: map[string]json.RawMessage{capability: json.RawMessage(`{}`)}}
		err := prov.validateUpdateGating(userCtx(), req, &StoredSpec{Capabilities: map[string]json.RawMessage{}})
		var gated *FieldGatedError
		if !errors.As(err, &gated) || !containsField(gated.Fields, "capabilities."+capability) {
			t.Fatalf("%s update gate = %v", capability, err)
		}
	}
}
