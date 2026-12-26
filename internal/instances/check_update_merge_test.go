package instances

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

// The update precheck must merge capabilities the way Update does: a request
// carries only the changes ({"id": null} removes one), not the whole map.
// Replacing the map with the change set made removing agenthive-access fail
// with "needs tools that are only in the toolbox" while the toolbox was on.
func TestCheckUpdateAvailableMergesCapabilityChanges(t *testing.T) {
	ctx := context.Background()
	k8s := fake.NewSimpleClientset()
	store := NewStore(k8s, newFakeDynamic(), storeTestNS)
	settings := NewAgentSettingsStore(k8s, storeTestNS)
	settings.SetDefaultToolsImage("example.com/agent-tools", "v1")
	settings.SetDefaultRuntimeImage("example.com/agent-runtime", "v1")
	spec := StoredSpec{
		Name: "parent", ID: "bcdfghjklmnq", Namespace: "hive-bcdfghjklmnq",
		AgentType: AgentOpenCode, Mode: "persistent", Owner: "local:alice",
		ImageRepository: "example.com/agent", ImageTag: "v1",
		Capabilities: map[string]json.RawMessage{
			"toolbox":          json.RawMessage(`{"delivery":"copy"}`),
			"agenthive-access": json.RawMessage(`{"maxChildren":2}`),
		},
	}
	normalizeCapabilities(&spec)
	if err := store.Reserve(ctx, spec, "req-1"); err != nil {
		t.Fatal(err)
	}
	if err := store.UpdateStatus(ctx, spec.ID, func(status *v1alpha1.AgentInstanceStatus) {
		status.Provisioning = false
		status.ObservedRequest = "req-1"
		status.ObservedGeneration = 1
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := k8s.CoreV1().Namespaces().Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: spec.Namespace}}, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	cfg := DefaultConfig()
	cfg.AuthMode = "local"
	p := &Provisioner{k8s: k8s, store: store, agentSettings: settings, cfg: cfg}
	p.hostCache = newHostnameCache(p.buildHostIndex)

	// The agent has agenthive-access without stored childEgressPresets and no
	// presets of its own. Neither an unrelated edit nor turning the capability
	// on may fail on a list the user never set (#1285).
	if _, err := p.CheckUpdateAvailable(ctx, spec.ID, UpdateRequest{Tags: []string{"edited"}}); err != nil {
		t.Fatalf("unrelated edit: %v", err)
	}
	if _, err := p.CheckUpdateAvailable(ctx, spec.ID, UpdateRequest{Capabilities: map[string]json.RawMessage{"agenthive-access": json.RawMessage(`{"maxChildren":3}`)}}); err != nil {
		t.Fatalf("setting agenthive-access: %v", err)
	}

	// Turning agenthive-access off keeps the toolbox: accepted.
	if _, err := p.CheckUpdateAvailable(ctx, spec.ID, UpdateRequest{Capabilities: map[string]json.RawMessage{"agenthive-access": json.RawMessage(`null`)}}); err != nil {
		t.Fatalf("removing agenthive-access: %v", err)
	}
	// Turning the toolbox off while agenthive-access stays: still refused.
	_, err := p.CheckUpdateAvailable(ctx, spec.ID, UpdateRequest{Capabilities: map[string]json.RawMessage{"toolbox": json.RawMessage(`null`)}})
	if err == nil || !strings.Contains(err.Error(), "toolbox") {
		t.Fatalf("removing the toolbox under agenthive-access: err = %v, want a toolbox error", err)
	}
	// The check must not change the stored spec.
	stored, err := store.GetByID(ctx, spec.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := stored.Capabilities["agenthive-access"]; !ok {
		t.Fatalf("CheckUpdateAvailable changed the stored capabilities: %v", stored.Capabilities)
	}
}

// validateUpdateCapabilities works on a copy: the caller's spec keeps its map.
func TestValidateUpdateCapabilitiesDoesNotMutateExisting(t *testing.T) {
	existing := &StoredSpec{AgentType: AgentOpenCode, Mode: "persistent", Capabilities: map[string]json.RawMessage{
		"toolbox":          json.RawMessage(`{"delivery":"copy"}`),
		"agenthive-access": json.RawMessage(`{"maxChildren":2}`),
	}}
	p := &Provisioner{cfg: DefaultConfig()}
	_ = p.validateUpdateCapabilities(context.Background(), existing, UpdateRequest{Capabilities: map[string]json.RawMessage{"agenthive-access": json.RawMessage(`null`)}})
	if _, ok := existing.Capabilities["agenthive-access"]; !ok {
		t.Fatal("validateUpdateCapabilities deleted agenthive-access from the existing spec's map")
	}
}

// Update itself must accept agenthive-access on an agent without egress
// presets too, and store an empty list for its children (#1285).
func TestUpdateAddsAgentHiveAccessWithoutEgressPresets(t *testing.T) {
	spec := baseSandboxSpec()
	spec.EgressPresets = nil
	p, _ := newSandboxUpdateProvisioner(t, spec)
	p.cfg.AuthMode = "local"
	if _, err := p.Update(context.Background(), testInstanceID, UpdateRequest{Capabilities: map[string]json.RawMessage{"agenthive-access": json.RawMessage(`{"maxChildren":3}`)}}, false); err != nil {
		t.Fatalf("adding agenthive-access: %v", err)
	}
	stored, err := p.store.GetByID(context.Background(), testInstanceID)
	if err != nil {
		t.Fatal(err)
	}
	var config map[string]json.RawMessage
	if err := json.Unmarshal(stored.Capabilities["agenthive-access"], &config); err != nil {
		t.Fatal(err)
	}
	if string(config["childEgressPresets"]) != "[]" {
		t.Errorf("stored childEgressPresets = %s, want []", config["childEgressPresets"])
	}
}
