package instances

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"k8s.io/client-go/kubernetes/fake"
)

func TestCodeServerImageSupportsSignIn(t *testing.T) {
	tests := []struct {
		image string
		want  bool
	}{
		{`{"repository":"ghcr.io/vadimzharov/agenthive-code-server","tag":"v0.1.2"}`, false},
		{`{"repository":"registry.example/team/agenthive-code-server","tag":"v0.1.3"}`, true},
		{`{"repository":"registry.example/team/agenthive-code-server","tag":"sha-abcd"}`, true},
		{`{"repository":"registry.example/team/custom-code-server","tag":"v0.2.0"}`, false},
		{`{}`, false},
	}
	for _, tc := range tests {
		if got := CodeServerImageSupportsSignIn(tc.image); got != tc.want {
			t.Errorf("CodeServerImageSupportsSignIn(%s) = %v, want %v", tc.image, got, tc.want)
		}
	}
}

func TestCodeServerSignInImageCheckOnlyForExternalURL(t *testing.T) {
	ctx := context.Background()
	store := NewAgentSettingsStore(fake.NewSimpleClientset(), "ns")
	if err := store.SetHarnessCapabilityImages(ctx, HarnessCapabilityImages{CodeServerRepository: "codercom/code-server", CodeServerTag: "4.110.0"}); err != nil {
		t.Fatal(err)
	}
	p := &Provisioner{agentSettings: store, cfg: ProvisionerConfig{AuthMode: "local", SurfacePublicHost: "agenthive.example.com"}}
	spec := func(external bool) StoredSpec {
		raw := fmt.Sprintf(`{"ide":{"external":%t,"host":"ide.example.com","auth":"agenthive"}}`, external)
		return StoredSpec{Capabilities: map[string]json.RawMessage{"code-server": json.RawMessage(raw)}}
	}
	if err := p.validateSurfaceAuthAvailability(ctx, spec(false), nil); err != nil {
		t.Errorf("unexposed IDE: %v", err)
	}
	if err := p.validateSurfaceAuthAvailability(ctx, spec(true), nil); err == nil || !strings.Contains(err.Error(), "IDE image does not support") {
		t.Errorf("exposed IDE with a custom image: got %v", err)
	}
}
