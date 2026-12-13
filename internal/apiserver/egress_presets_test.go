package apiserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	networkingv1 "k8s.io/api/networking/v1"
	apix "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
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

func TestBuildEgressOwnerOverrideGate(t *testing.T) {
	s := newCatalogTestServer(t)
	s.authMode = AuthModeLocal
	caps := map[string]json.RawMessage{"buildkit": json.RawMessage(`{"buildEgressPresets":["internet-only"]}`)}
	userRequest := httptest.NewRequest(http.MethodPost, "/api/instances", nil).WithContext(withIdentity(context.Background(), Identity{Subject: "local:alice", Role: "user"}, "user"))
	denied := httptest.NewRecorder()
	if s.validateBuildEgressOverride(denied, userRequest, caps) || denied.Code != http.StatusForbidden {
		t.Fatalf("owner override without setting allowed: %d", denied.Code)
	}
	if err := s.agentSettings.PatchCapabilityFleetSettings(context.Background(), map[string]string{"capability.buildkit.ownersMayChangeBuildEgress": "true"}); err != nil {
		t.Fatal(err)
	}
	allowed := httptest.NewRecorder()
	if !s.validateBuildEgressOverride(allowed, userRequest, caps) {
		t.Fatalf("owner override with setting denied: %d %s", allowed.Code, allowed.Body.String())
	}
	adminRequest := httptest.NewRequest(http.MethodPost, "/api/instances", nil).WithContext(withIdentity(context.Background(), Identity{Subject: "local:admin", Role: "admin"}, "admin"))
	admin := httptest.NewRecorder()
	if !s.validateBuildEgressOverride(admin, adminRequest, caps) {
		t.Fatalf("admin override denied: %d", admin.Code)
	}
}

func TestUnknownBuildFleetPresetReturns422(t *testing.T) {
	s := newCatalogTestServer(t).Server
	scheme := runtime.NewScheme()
	if err := v1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	s.SetDefinitionClient(fake.NewClientBuilder().WithScheme(scheme).Build(), "agenthive")
	body := `{"values":{"defaultBuildEgressPresets":["missing"]}}`
	req := httptest.NewRequest(http.MethodPut, "/api/capabilities/buildkit/fleet-settings", strings.NewReader(body))
	req.SetPathValue("id", "buildkit")
	rec := httptest.NewRecorder()
	s.handleSetCapabilityFleetSettings(rec, req)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("unknown fleet preset status = %d, body=%s", rec.Code, rec.Body.String())
	}
}

func TestDeleteEgressPresetInUseReturnsAgentNames(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := v1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	preset := &v1alpha1.EgressPreset{ObjectMeta: metav1.ObjectMeta{Name: "internet", Namespace: "agenthive"}, Spec: v1alpha1.EgressPresetSpec{Attach: "optional"}}
	agent := &v1alpha1.AgentInstance{ObjectMeta: metav1.ObjectMeta{Name: "agent-1", Namespace: "agenthive"}, Spec: v1alpha1.AgentInstanceSpec{Name: "my-agent", EgressPresets: []string{"internet"}, Capabilities: map[string]apix.JSON{
		"buildkit":         {Raw: []byte(`{"buildEgressPresets":["internet"]}`)},
		"agenthive-access": {Raw: []byte(`{"childEgressPresets":["internet"]}`)},
	}}}
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(preset, agent).Build()
	s := newCatalogTestServer(t).Server
	s.SetDefinitionClient(c)
	if err := s.agentSettings.PatchCapabilityFleetSettings(context.Background(), map[string]string{"capability.buildkit.defaultBuildEgressPresets": `[]`}); err != nil {
		t.Fatal(err)
	}
	s.authMode = AuthModeProxy
	s.authenticator = definitionTestAuth{role: "admin"}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodDelete, "/api/egress-presets/internet", nil)
	s.mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), `"agents":["my-agent"]`) || !strings.Contains(rec.Body.String(), `"buildEgress":["my-agent"]`) || !strings.Contains(rec.Body.String(), `"childrenLists":["my-agent"]`) || !strings.Contains(rec.Body.String(), `"fleetDefault":false`) {
		t.Fatalf("in-use response = %d %s", rec.Code, rec.Body.String())
	}
	var stillThere v1alpha1.EgressPreset
	if err := c.Get(context.Background(), client.ObjectKeyFromObject(preset), &stillThere); err != nil {
		t.Fatalf("preset was deleted despite conflict: %v", err)
	}
}

func TestEgressPresetUsageSharedWithDeleteAndRequiredNotListed(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := v1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	objects := []client.Object{
		&v1alpha1.EgressPreset{ObjectMeta: metav1.ObjectMeta{Name: "picked", Namespace: "agenthive"}, Spec: v1alpha1.EgressPresetSpec{Attach: "optional"}},
		&v1alpha1.EgressPreset{ObjectMeta: metav1.ObjectMeta{Name: "required", Namespace: "agenthive"}, Spec: v1alpha1.EgressPresetSpec{Attach: "required"}},
		&v1alpha1.AgentInstance{ObjectMeta: metav1.ObjectMeta{Name: "agent", Namespace: "agenthive"}, Spec: v1alpha1.AgentInstanceSpec{Name: "agent", EgressPresets: []string{"picked"}, Capabilities: map[string]apix.JSON{
			"buildkit": {Raw: []byte(`{"buildEgressPresets":["picked"]}`)}, "agenthive-access": {Raw: []byte(`{"childEgressPresets":["picked"]}`)},
		}}},
	}
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(objects...).Build()
	s := newCatalogTestServer(t).Server
	if err := s.agentSettings.PatchCapabilityFleetSettings(context.Background(), map[string]string{"capability.buildkit.defaultBuildEgressPresets": `["picked"]`}); err != nil {
		t.Fatal(err)
	}
	got, err := s.egressPresetUsages(context.Background(), c, "agenthive", []v1alpha1.EgressPreset{*objects[0].(*v1alpha1.EgressPreset), *objects[1].(*v1alpha1.EgressPreset)})
	if err != nil {
		t.Fatal(err)
	}
	u := got["picked"]
	if len(u.UsedBy) != 1 || len(u.UsedByBuildEgress) != 1 || len(u.UsedByChildrenLists) != 1 || len(u.UsedBySettings) != 1 {
		t.Fatalf("usage=%+v", u)
	}
	if len(got["required"].UsedBy) != 0 {
		t.Fatalf("Required preset should not list every agent: %+v", got["required"])
	}
}
