package apiserver

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestWarningsForEgressPreset(t *testing.T) {
	preset := &v1alpha1.EgressPreset{Spec: v1alpha1.EgressPresetSpec{Egress: []networkingv1.NetworkPolicyEgressRule{
		{},
		{To: []networkingv1.NetworkPolicyPeer{{IPBlock: &networkingv1.IPBlock{CIDR: "10.0.0.0/8"}}}},
		{To: []networkingv1.NetworkPolicyPeer{{NamespaceSelector: &metav1.LabelSelector{}}}},
		{To: []networkingv1.NetworkPolicyPeer{{NamespaceSelector: &metav1.LabelSelector{MatchExpressions: []metav1.LabelSelectorRequirement{{Key: "team", Operator: metav1.LabelSelectorOpDoesNotExist}}}}}},
	}}}
	withoutCilium := strings.Join(warningsForEgressPreset(preset, false), "\n")
	if strings.Contains(withoutCilium, "On Cilium") {
		t.Fatalf("Cilium-only warning returned without Cilium: %s", withoutCilium)
	}
	warnings := strings.Join(warningsForEgressPreset(preset, true), "\n")
	for _, want := range []string{"On Cilium, IP ranges", "empty to list", "namespace selector can include hive-*"} {
		if !strings.Contains(warnings, want) {
			t.Errorf("warnings %q missing %q", warnings, want)
		}
	}
}

func TestDeleteEgressPresetInUseReturnsAgentNames(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := v1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	preset := &v1alpha1.EgressPreset{ObjectMeta: metav1.ObjectMeta{Name: "internet", Namespace: "agenthive"}, Spec: v1alpha1.EgressPresetSpec{Attach: "optional"}}
	agent := &v1alpha1.AgentInstance{ObjectMeta: metav1.ObjectMeta{Name: "agent-1", Namespace: "agenthive"}, Spec: v1alpha1.AgentInstanceSpec{Name: "my-agent", EgressPresets: []string{"internet"}}}
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(preset, agent).Build()
	s := newCatalogTestServer(t).Server
	s.SetDefinitionClient(c)
	s.authMode = AuthModeProxy
	s.authenticator = definitionTestAuth{role: "admin"}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodDelete, "/api/egress-presets/internet", nil)
	s.mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), `"agents":["my-agent"]`) {
		t.Fatalf("in-use response = %d %s", rec.Code, rec.Body.String())
	}
	var stillThere v1alpha1.EgressPreset
	if err := c.Get(context.Background(), client.ObjectKeyFromObject(preset), &stillThere); err != nil {
		t.Fatalf("preset was deleted despite conflict: %v", err)
	}
}
