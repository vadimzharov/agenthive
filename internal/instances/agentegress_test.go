package instances

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestBuildEgressSelectionRejectsRequiredPreset(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := v1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	optional := &v1alpha1.EgressPreset{ObjectMeta: metav1.ObjectMeta{Namespace: "agenthive", Name: "optional"}, Spec: v1alpha1.EgressPresetSpec{Attach: "optional"}}
	required := &v1alpha1.EgressPreset{ObjectMeta: metav1.ObjectMeta{Namespace: "agenthive", Name: "required"}, Spec: v1alpha1.EgressPresetSpec{Attach: "required"}}
	p := NewProvisioner(nil, nil, nil, nil, nil, nil, nil, nil, ProvisionerConfig{}, nil)
	p.SetDefinitionClient(fake.NewClientBuilder().WithScheme(scheme).WithObjects(optional, required).Build(), "agenthive")
	if err := p.validateBuildEgressPresetSelection(context.Background(), []string{"optional"}); err != nil {
		t.Fatalf("optional build preset rejected: %v", err)
	}
	if err := p.validateBuildEgressPresetSelection(context.Background(), []string{"required"}); err == nil {
		t.Fatal("required preset accepted for build egress")
	}
	effective := p.effectiveEgressPresetNames(context.Background(), StoredSpec{EgressPresets: []string{"optional"}})
	if len(effective) != 2 || effective[0] != "optional" || effective[1] != "required" {
		t.Fatalf("required preset not included for child agent: %v", effective)
	}
}

func TestDefaultChildEgressPresetsUsesChosenPresets(t *testing.T) {
	spec := StoredSpec{EgressPresets: []string{"chosen"}, Capabilities: map[string]json.RawMessage{"agenthive-access": json.RawMessage(`{"maxChildren":3}`)}}
	defaultChildEgressPresets(&spec)
	var got struct {
		Presets []string `json:"childEgressPresets"`
	}
	if err := json.Unmarshal(spec.Capabilities["agenthive-access"], &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Presets) != 1 || got.Presets[0] != "chosen" {
		t.Fatalf("child egress defaults = %v", got.Presets)
	}
}
