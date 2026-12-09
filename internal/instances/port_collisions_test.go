package instances

import (
	"encoding/json"
	"testing"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/capabilityseeds"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/yaml"
)

func TestValidateContainerPortCollisions(t *testing.T) {
	tests := []struct {
		name string
		uses []containerPortUse
		want string
	}{
		{name: "no collision", uses: []containerPortUse{{name: "code-server", port: 8080, capability: true}, {name: "web-share", port: 8081, capability: true}, {name: "agent terminal", port: 7681}}},
		{name: "capability versus capability", uses: []containerPortUse{{name: "code-server", port: 8080, capability: true}, {name: "web-share", port: 8080, capability: true}}, want: "capabilities code-server and web-share both use container port 8080"},
		{name: "capability versus harness", uses: []containerPortUse{{name: "custom-ui", port: 7681, capability: true}, {name: "agent terminal", port: 7681}}, want: "capability custom-ui and agent terminal both use container port 7681"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateContainerPortCollisions(tt.uses)
			if tt.want == "" && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if tt.want != "" && (err == nil || err.Error() != tt.want) {
				t.Fatalf("error = %v, want %q", err, tt.want)
			}
		})
	}
}

func TestDisabledCapabilityPortsAreIgnored(t *testing.T) {
	caps := []v1alpha1.AgentCapability{
		{ObjectMeta: metav1.ObjectMeta{Name: "enabled"}, Spec: v1alpha1.AgentCapabilitySpec{Agent: &v1alpha1.AgentSpec{Sidecars: []v1alpha1.ContainerSpec{{Name: "enabled-sidecar", Ports: []v1alpha1.ContainerPortSpec{{ContainerPort: 8080}}}}}}},
		{ObjectMeta: metav1.ObjectMeta{Name: "disabled"}, Spec: v1alpha1.AgentCapabilitySpec{Agent: &v1alpha1.AgentSpec{Sidecars: []v1alpha1.ContainerSpec{{Name: "disabled-sidecar", Ports: []v1alpha1.ContainerPortSpec{{ContainerPort: 8080}}}}}}},
	}
	uses := enabledCapabilityPortUses(map[string]json.RawMessage{"enabled": json.RawMessage(`{}`)}, caps)
	if len(uses) != 1 || uses[0].name != "enabled" {
		t.Fatalf("enabled uses = %#v, want only enabled capability", uses)
	}
	if err := validateContainerPortCollisions(uses); err != nil {
		t.Fatalf("disabled capability caused a collision: %v", err)
	}
}

func TestCapabilitySeedsHaveUniquePortsOutsideHarness(t *testing.T) {
	var uses []containerPortUse
	for _, seed := range capabilityseeds.Seeds() {
		var cap v1alpha1.AgentCapability
		if err := yaml.Unmarshal([]byte(seed.YAML), &cap); err != nil {
			t.Fatalf("parse seed %s: %v", seed.ID, err)
		}
		if cap.Spec.Agent == nil {
			continue
		}
		for _, sidecar := range cap.Spec.Agent.Sidecars {
			for _, port := range sidecar.Ports {
				uses = append(uses, containerPortUse{name: seed.ID, port: port.ContainerPort, capability: true})
			}
		}
	}
	if err := validateContainerPortCollisions(uses); err != nil {
		t.Fatal(err)
	}
	if err := validateContainerPortCollisions(append(append([]containerPortUse(nil), uses...), harnessContainerPorts...)); err != nil {
		t.Fatal(err)
	}
}
