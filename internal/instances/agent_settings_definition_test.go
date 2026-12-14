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

func TestChartAgentResourceDefaultsSeedOnlyOnceAndKeepUnknownIDs(t *testing.T) {
	p := seededDefinitions(t)
	settings := NewAgentSettingsStore(k8sfake.NewSimpleClientset(), "agenthive")
	settings.SetDefinitionClient(p.definitionClient)
	settings.SetDefaultAgentResourcesJSON(`{"opencode":{"requestsCpu":"500m","limitsCpu":"2"},"future-agent":{"requestsMemory":"1Gi"}}`)
	if err := settings.SeedAgentDefinitionResources(context.Background()); err != nil {
		t.Fatal(err)
	}
	seeded, err := settings.GetAgentDefinitionSettings(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if seeded["opencode"].Resources.RequestsCPU != "500m" || seeded["opencode"].Resources.LimitsCPU != "2" || seeded["future-agent"].Resources.RequestsMemory != "1Gi" {
		t.Fatalf("chart resources were not seeded: %#v", seeded)
	}
	if err := settings.SetDefinitionResourceDefaults(context.Background(), AgentOpenCode, AgentDefinitionResources{RequestsCPU: "750m"}); err != nil {
		t.Fatal(err)
	}
	settings.SetDefaultAgentResourcesJSON(`{"opencode":{"requestsCpu":"900m"}}`)
	if err := settings.SeedAgentDefinitionResources(context.Background()); err != nil {
		t.Fatal(err)
	}
	seeded, err = settings.GetAgentDefinitionSettings(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if seeded["opencode"].Resources.RequestsCPU != "750m" || seeded["future-agent"].Resources.RequestsMemory != "1Gi" {
		t.Fatalf("second seed replaced live settings or dropped unknown ID: %#v", seeded)
	}
}

func TestDeletedDefinitionResourceSettingIsRemovableOrphan(t *testing.T) {
	p := seededDefinitions(t)
	settings := NewAgentSettingsStore(k8sfake.NewSimpleClientset(), "agenthive")
	settings.SetDefinitionClient(p.definitionClient)
	settings.SetDefaultAgentResourcesJSON(`{"deleted-agent":{"requestsCpu":"500m"}}`)
	if err := settings.SeedAgentDefinitionResources(context.Background()); err != nil {
		t.Fatal(err)
	}
	rows, err := settings.GetAllResourceDefaults(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, row := range rows {
		if row.AgentType == "deleted-agent" && row.Orphan {
			found = true
		}
	}
	if !found {
		t.Fatal("deleted definition's saved settings were not listed as an orphan")
	}
	if err := settings.PatchDefinitionResourceDefaults(context.Background(), "deleted-agent", AgentResourceDefaultRequest{Remove: true}); err != nil {
		t.Fatal(err)
	}
	rows, err = settings.GetAllResourceDefaults(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		if row.AgentType == "deleted-agent" {
			t.Fatal("removed orphan setting is still listed")
		}
	}
}
