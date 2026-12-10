package instances

import (
	"context"
	"testing"

	"github.com/vadimzharov/agenthive/internal/agentseeds"
	k8sfake "k8s.io/client-go/kubernetes/fake"
)

func TestDefinitionBackedAgentSettingsEnumerateSeededDefinitions(t *testing.T) {
	p := seededDefinitions(t)
	settings := NewAgentSettingsStore(k8sfake.NewSimpleClientset(), "agenthive")
	settings.SetDefinitionClient(p.definitionClient)
	ctx := context.Background()

	images, err := settings.GetAll(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(images) != len(agentseeds.Seeds()) {
		t.Fatalf("image defaults count=%d want %d seeded definitions", len(images), len(agentseeds.Seeds()))
	}
	foundPi := false
	for _, image := range images {
		if image.AgentType == AgentType("pi") {
			foundPi = true
			if image.Repository != "node" || image.Tag != "24-alpine" || image.DisplayName != "pi" {
				t.Fatalf("pi image default=%+v", image)
			}
		}
	}
	if !foundPi {
		t.Fatal("pi missing from image defaults")
	}

	if err := settings.Set(ctx, AgentType("pi"), "node", "24-alpine-custom"); err != nil {
		t.Fatalf("set pi image default: %v", err)
	}
	if err := settings.SetResourceDefaults(ctx, AgentType("pi"), "500m", "1Gi", "3Gi"); err != nil {
		t.Fatalf("set pi resource defaults: %v", err)
	}
	images, err = settings.GetAll(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, image := range images {
		if image.AgentType == AgentType("pi") && (image.Repository != "node" || image.Tag != "24-alpine-custom") {
			t.Fatalf("updated pi image default=%+v", image)
		}
	}
	resources, err := settings.GetAllResourceDefaults(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, resource := range resources {
		if resource.AgentType == AgentType("pi") {
			if resource.RequestsCPU != "500m" || resource.RequestsMemory != "1Gi" || resource.LimitsMemory != "3Gi" {
				t.Fatalf("updated pi resources=%+v", resource)
			}
			return
		}
	}
	t.Fatal("pi missing from resource defaults")
}
