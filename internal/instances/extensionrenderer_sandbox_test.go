package instances

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/capabilityseeds"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/yaml"
)

// TestBuildAdditionsRendersK8sSandbox: since #342 the sandbox's env
// (K8S_SANDBOX_NAMESPACE), service-account token and skill come only from
// rendering its AgentCapability CR; no chart template reads
// .Values.k8sSandbox. So the renderer must not skip k8s-sandbox like the
// hard-coded catalog ids, even though its namespace is handled separately.
func TestBuildAdditionsRendersK8sSandbox(t *testing.T) {
	ns := "test"
	var cap v1alpha1.AgentCapability
	for _, s := range capabilityseeds.Seeds() {
		if s.ID == "k8s-sandbox" {
			if err := yaml.Unmarshal([]byte(s.YAML), &cap); err != nil {
				t.Fatalf("unmarshal k8s-sandbox seed: %v", err)
			}
		}
	}
	cap.Namespace = ns
	cap.Status.Conditions = []metav1.Condition{{Type: "Valid", Status: metav1.ConditionTrue, Reason: "Valid", ObservedGeneration: 0}}
	r := NewExtensionRenderer(newRendererClient(t, &cap), ns)

	spec := StoredSpec{
		ID:                "abc",
		Name:              "sbx",
		Namespace:         "agent-sbx",
		K8sSandboxEnabled: true,
		Capabilities:      map[string]json.RawMessage{"k8s-sandbox": json.RawMessage(`{}`)},
	}
	additions, skills, errs := r.BuildAdditions(context.Background(), spec, nil, nil, RoutingSettings{})
	if len(errs) > 0 {
		t.Fatalf("unexpected errors: %v", errs)
	}
	if _, ok := skills["k8s-sandbox"]; !ok {
		t.Errorf("k8s-sandbox skill not rendered; skills = %v", keysOf(skills))
	}
	raw, _ := json.Marshal(additions)
	if !strings.Contains(string(raw), "K8S_SANDBOX_NAMESPACE") {
		t.Errorf("K8S_SANDBOX_NAMESPACE not in the pod additions: %s", raw)
	}
}

func keysOf(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
