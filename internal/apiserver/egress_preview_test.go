package apiserver

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/egresspolicy"
	"github.com/vadimzharov/agenthive/internal/egressrequirements"
	"github.com/vadimzharov/agenthive/internal/instances"
	"github.com/vadimzharov/agenthive/internal/netdiagram"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func setupEgressPreviewServer(t *testing.T) *testServer {
	t.Helper()
	ts := newTestServer(t)
	settings := instances.NewAgentSettingsStore(ts.k8s, testNS)
	if err := settings.SetNetworkPolicySetting(context.Background(), instances.NetworkPolicySetting{Mode: "open", IngressFrom: []instances.NetworkPolicyPeer{}, AgentEgress: "open"}); err != nil {
		t.Fatal(err)
	}
	ts.agentSettings = settings
	ts.provisioner.SetAgentSettings(settings)
	return ts
}

func TestGetAgentEgressSettingsUserReadableAndUnauthenticatedDenied(t *testing.T) {
	ts := newCatalogTestServer(t)
	resp := ts.do(http.MethodGet, "/api/settings/agent-egress", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("authenticated user status=%d", resp.StatusCode)
	}
	var got map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"agentEgress", "cilium", "defaultBuildEgressPresets", "ownersMayChangeBuildEgress"} {
		if _, ok := got[key]; !ok {
			t.Errorf("missing %q in response: %v", key, got)
		}
	}
	if _, ok := got["ingressFrom"]; ok {
		t.Errorf("response unexpectedly includes ingress data: %v", got)
	}

	ts.authMode = "fake"
	ts.authenticator = &fakeAuthenticator{id: Identity{}}
	denied := ts.do(http.MethodGet, "/api/settings/agent-egress", nil)
	if denied.StatusCode != http.StatusUnauthorized {
		t.Errorf("unauthenticated status=%d, want %d", denied.StatusCode, http.StatusUnauthorized)
	}
}

func TestEgressPresetPreviewUsesSharedPolicyNames(t *testing.T) {
	ts := newCatalogTestServer(t)
	if err := ts.agentSettings.SetNetworkPolicySetting(context.Background(), instances.NetworkPolicySetting{Mode: "open", AgentEgress: "restricted", IngressFrom: []instances.NetworkPolicyPeer{}}); err != nil {
		t.Fatal(err)
	}
	scheme := runtime.NewScheme()
	if err := v1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	definitions := fake.NewClientBuilder().WithScheme(scheme).Build()
	ts.SetDefinitionClient(definitions)
	spec := instances.StoredSpec{Name: "preview-agent", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp", Owner: "local:alice", AgentType: instances.AgentOpenCode}
	if err := ts.store.Reserve(context.Background(), spec, "request"); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/egress-presets/future/preview", strings.NewReader(`{"attach":"required"}`))
	req.SetPathValue("name", "future")
	rec := httptest.NewRecorder()
	ts.handlePreviewEgressPreset(rec, req)
	if rec.Code != 200 {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	var got struct {
		Affected []struct {
			Agent egressPreviewAgent `json:"agent"`
			Added []string           `json:"policiesAdded"`
		} `json:"affectedAgents"`
		Warnings []string `json:"warnings"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Affected) != 1 || got.Affected[0].Agent.ID != spec.ID || len(got.Affected[0].Added) != 1 || got.Affected[0].Added[0] != egresspolicy.PresetPolicyName("future") {
		t.Fatalf("preview=%+v", got)
	}
}

func TestNetworkPolicyPreviewWarnsForPrivateRemoteAndNPMAgent(t *testing.T) {
	ts := setupEgressPreviewServer(t)
	for _, spec := range []instances.StoredSpec{
		{Name: "private-repo", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp", Owner: "local:alice", AgentType: instances.AgentOpenCode, RepoURL: "https://10.0.0.8/org/repo.git"},
		{Name: "npm-agent", ID: "qrstvwxz24567", Namespace: "hive-qrstvwz24567", Owner: "local:bob", AgentType: instances.AgentClaude},
	} {
		if err := ts.store.Reserve(context.Background(), spec, "request-"+spec.ID); err != nil {
			t.Fatal(err)
		}
	}
	body := `{"mode":"open","agentEgress":"restricted","ingressFrom":[]}`
	req := httptest.NewRequest(http.MethodPost, "/api/settings/network-policy/preview", strings.NewReader(body))
	rec := httptest.NewRecorder()
	ts.handlePreviewNetworkPolicy(rec, req)
	if rec.Code != 200 {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	var got struct {
		Diagram      netdiagram.Diagram `json:"diagram"`
		SavedDiagram netdiagram.Diagram `json:"savedDiagram"`
		Warnings     []struct {
			Agent  egressPreviewAgent `json:"agent"`
			Reason string             `json:"reason"`
		} `json:"warnings"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Diagram.In) == 0 || len(got.Diagram.Out) == 0 || len(got.SavedDiagram.Out) == 0 {
		t.Fatalf("preview diagrams missing: %+v", got)
	}
	private, npm := false, false
	for _, warning := range got.Warnings {
		if warning.Agent.Name == "private-repo" && strings.Contains(warning.Reason, "private address") {
			private = true
		}
		if warning.Agent.Name == "npm-agent" && strings.Contains(warning.Reason, "npm") {
			npm = true
		}
	}
	if !private || !npm {
		t.Fatalf("expected private remote and npm warnings, got %+v", got.Warnings)
	}
}

func TestInstanceNetworkAuthorizationMatchesInstanceRead(t *testing.T) {
	ts := setupEgressPreviewServer(t)
	spec := instances.StoredSpec{Name: "owned", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp", Owner: "local:alice", AgentType: instances.AgentOpenCode}
	if err := ts.store.Reserve(context.Background(), spec, "request"); err != nil {
		t.Fatal(err)
	}
	call := func(subject, role string) int {
		req := httptest.NewRequest(http.MethodGet, "/api/instances/bcdfghjklmnp/network", nil)
		req.SetPathValue("id", spec.ID)
		req = req.WithContext(withIdentity(context.Background(), Identity{Subject: subject, Role: role}, role))
		rec := httptest.NewRecorder()
		ts.handleInstanceNetwork(rec, req)
		return rec.Code
	}
	if got := call("local:alice", "user"); got != 200 {
		t.Fatalf("owner status=%d", got)
	}
	if got := call("local:bob", "user"); got != 404 {
		t.Fatalf("other user status=%d, want 404", got)
	}
	if got := call("local:admin", "admin"); got != 200 {
		t.Fatalf("admin status=%d", got)
	}
}

func TestInstanceNetworkResponseShape(t *testing.T) {
	ts := setupEgressPreviewServer(t)
	spec := instances.StoredSpec{Name: "network-shape", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp", Owner: "local:alice", AgentType: instances.AgentOpenCode}
	if err := ts.store.Reserve(context.Background(), spec, "request"); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/instances/"+spec.ID+"/network", nil)
	req.SetPathValue("id", spec.ID)
	req = req.WithContext(withIdentity(context.Background(), Identity{Subject: "local:alice", Role: "user"}, "user"))
	rec := httptest.NewRecorder()
	ts.handleInstanceNetwork(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	var response map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if _, ok := response["applied"]; !ok {
		t.Fatal("top-level applied condition missing")
	}
	var namespaces []struct {
		Role     string           `json:"role"`
		Name     string           `json:"name"`
		Policies []map[string]any `json:"policies"`
	}
	if err := json.Unmarshal(response["namespaces"], &namespaces); err != nil {
		t.Fatalf("namespaces is not a list: %v", err)
	}
	if len(namespaces) != 3 || namespaces[0].Role != "agent" || namespaces[1].Role != "build" || namespaces[2].Role != "sandbox" {
		t.Fatalf("namespace roles = %+v", namespaces)
	}
	for _, namespace := range namespaces {
		for _, policy := range namespace.Policies {
			if _, ok := policy["EgressPoliciesApplied"]; ok {
				t.Fatalf("condition duplicated in namespace entry: %v", policy)
			}
		}
	}
	requirements := networkRequirements([]egressrequirements.Requirement{{Capability: "k8s-sandbox", Workload: egressrequirements.AgentWorkload, Target: egressrequirements.Target{Kind: egressrequirements.KubeAPIServerTarget}, Ports: []egressrequirements.Port{{Protocol: corev1.ProtocolTCP, Port: 6443}}}})
	encoded, err := json.Marshal(requirements)
	if err != nil {
		t.Fatal(err)
	}
	var got []map[string]any
	if err := json.Unmarshal(encoded, &got); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0]["capability"] != "k8s-sandbox" || got[0]["workload"] != "agent" {
		t.Fatalf("requirement shape = %v", got)
	}
	if target, ok := got[0]["target"].(map[string]any); !ok || target["kind"] != "kube-apiserver" {
		t.Fatalf("requirement target = %v", got[0]["target"])
	}
}

func TestNetworkPolicyPreviewRejectsRestrictedCiliumWithoutCRD(t *testing.T) {
	ts := setupEgressPreviewServer(t)
	req := httptest.NewRequest(http.MethodPost, "/api/settings/network-policy/preview", strings.NewReader(`{"mode":"restricted-cilium","ingressFrom":[]}`))
	rec := httptest.NewRecorder()
	ts.handlePreviewNetworkPolicy(rec, req)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestNetworkSettingsValidationPrecedesAttachWrites(t *testing.T) {
	ts := setupEgressPreviewServer(t)
	scheme := runtime.NewScheme()
	if err := v1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	definitions := fake.NewClientBuilder().WithScheme(scheme).WithObjects(&v1alpha1.EgressPreset{ObjectMeta: metav1.ObjectMeta{Namespace: testNS, Name: "demo"}, Spec: v1alpha1.EgressPresetSpec{Attach: "optional"}}).Build()
	ts.SetDefinitionClient(definitions)
	req := httptest.NewRequest(http.MethodPut, "/api/settings/network", strings.NewReader(`{"mode":"invalid","ingressFrom":[],"agentEgress":"open","attach":{"demo":"required"}}`))
	rec := httptest.NewRecorder()
	ts.handleSetNetworkSettings(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	var got v1alpha1.EgressPreset
	if err := definitions.Get(context.Background(), client.ObjectKey{Namespace: testNS, Name: "demo"}, &got); err != nil {
		t.Fatal(err)
	}
	if got.Spec.Attach != "optional" {
		t.Fatalf("attach changed to %q after validation failure", got.Spec.Attach)
	}
}

type failPresetUpdateClient struct {
	client.Client
	name string
}

func (c failPresetUpdateClient) Update(ctx context.Context, obj client.Object, opts ...client.UpdateOption) error {
	if preset, ok := obj.(*v1alpha1.EgressPreset); ok && preset.Name == c.name {
		return fmt.Errorf("injected preset update failure")
	}
	return c.Client.Update(ctx, obj, opts...)
}

func TestNetworkSettingsSaveRepeatsSafely(t *testing.T) {
	ts := setupEgressPreviewServer(t)
	body := `{"mode":"open","ingressFrom":[],"agentEgress":"open","attach":{}}`
	for i := 0; i < 2; i++ {
		req := httptest.NewRequest(http.MethodPut, "/api/settings/network", strings.NewReader(body))
		rec := httptest.NewRecorder()
		ts.handleSetNetworkSettings(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("pass %d status=%d body=%s", i, rec.Code, rec.Body.String())
		}
	}
}

func TestNetworkSettingsSaveReportsPresetFailurePerPart(t *testing.T) {
	ts := setupEgressPreviewServer(t)
	scheme := runtime.NewScheme()
	if err := v1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	base := fake.NewClientBuilder().WithScheme(scheme).WithObjects(
		&v1alpha1.EgressPreset{ObjectMeta: metav1.ObjectMeta{Namespace: ts.definitionNS, Name: "alpha"}, Spec: v1alpha1.EgressPresetSpec{Attach: "optional"}},
		&v1alpha1.EgressPreset{ObjectMeta: metav1.ObjectMeta{Namespace: ts.definitionNS, Name: "beta"}, Spec: v1alpha1.EgressPresetSpec{Attach: "optional"}},
		&v1alpha1.EgressPreset{ObjectMeta: metav1.ObjectMeta{Namespace: ts.definitionNS, Name: "gamma"}, Spec: v1alpha1.EgressPresetSpec{Attach: "optional"}},
	).Build()
	ts.SetDefinitionClient(failPresetUpdateClient{Client: base, name: "beta"})
	body := `{"mode":"open","ingressFrom":[],"agentEgress":"open","attach":{"alpha":"required","beta":"default","gamma":"required"}}`
	req := httptest.NewRequest(http.MethodPut, "/api/settings/network", strings.NewReader(body))
	rec := httptest.NewRecorder()
	ts.handleSetNetworkSettings(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	var result struct {
		Parts map[string]networkSavePart `json:"parts"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.Parts["attach:alpha"].Status != "saved" || result.Parts["attach:beta"].Status != "failed" || result.Parts["attach:gamma"].Status != "notAttempted" || result.Parts["network"].Status != "notAttempted" {
		t.Fatalf("parts=%+v", result.Parts)
	}
}

func TestInstanceAttachChangedUsesRequiredEffectiveSelection(t *testing.T) {
	ts := setupEgressPreviewServer(t)
	scheme := runtime.NewScheme()
	if err := v1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	definitions := fake.NewClientBuilder().WithScheme(scheme).WithObjects(
		&v1alpha1.EgressPreset{ObjectMeta: metav1.ObjectMeta{Namespace: ts.definitionNS, Name: "optional"}, Spec: v1alpha1.EgressPresetSpec{Attach: "optional"}},
		&v1alpha1.EgressPreset{ObjectMeta: metav1.ObjectMeta{Namespace: ts.definitionNS, Name: "explicit"}, Spec: v1alpha1.EgressPresetSpec{Attach: "optional"}},
		&v1alpha1.EgressPreset{ObjectMeta: metav1.ObjectMeta{Namespace: ts.definitionNS, Name: "required"}, Spec: v1alpha1.EgressPresetSpec{Attach: "required"}},
		&v1alpha1.EgressPreset{ObjectMeta: metav1.ObjectMeta{Namespace: ts.definitionNS, Name: "selected"}, Spec: v1alpha1.EgressPresetSpec{Attach: "optional"}},
	).Build()
	ts.SetDefinitionClient(definitions)
	ts.provisioner.SetDefinitionClient(definitions, ts.definitionNS)
	without := &instances.Instance{Spec: instances.StoredSpec{EgressPresets: []string{"selected"}}}
	with := &instances.Instance{Spec: instances.StoredSpec{EgressPresets: []string{"selected", "explicit"}}}
	cases := []struct {
		name            string
		agent           *instances.Instance
		proposed, saved map[string]string
		want            bool
	}{
		{"optional to required adds unselected", without, map[string]string{"optional": "required"}, map[string]string{"optional": "optional"}, true},
		{"optional to required already explicit", with, map[string]string{"explicit": "required"}, map[string]string{"explicit": "optional"}, false},
		{"required to optional removes unselected", without, map[string]string{"required": "optional"}, map[string]string{"required": "required"}, true},
		{"unchanged", without, map[string]string{"selected": "optional"}, map[string]string{"selected": "optional"}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := instanceAttachChanged(context.Background(), ts.provisioner, tc.agent, tc.proposed, tc.saved)
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Fatalf("changed=%v want %v", got, tc.want)
			}
		})
	}
}

func TestNetworkSettingsPreviewUsesNodePodRanges(t *testing.T) {
	ts := setupEgressPreviewServer(t)
	presets := v1alpha1.EgressPresetList{Items: []v1alpha1.EgressPreset{{ObjectMeta: metav1.ObjectMeta{Name: "pod-range"}, Spec: v1alpha1.EgressPresetSpec{Attach: "required", Egress: []networkingv1.NetworkPolicyEgressRule{{To: []networkingv1.NetworkPolicyPeer{{IPBlock: &networkingv1.IPBlock{CIDR: "10.42.1.0/24"}}}}}}}}}
	diagram, err := networkSettingsPreviewDiagram(ts.provisioner, []netip.Prefix{netip.MustParsePrefix("10.42.0.0/16")}, "restricted", "restricted", nil, presets, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range diagram.Out {
		if line.ID == "cluster" {
			if line.State != netdiagram.StatePartly || len(line.Places) != 1 || line.Places[0].Value != "10.42.1.0/24" {
				t.Fatalf("cluster preview=%+v", line)
			}
			return
		}
	}
	t.Fatal("cluster line missing")
}

// Editing presets doesn't change who can connect in, so the preview must show
// the same incoming connections as the saved diagram.
func TestInstanceNetworkPreviewKeepsIngress(t *testing.T) {
	ts := setupEgressPreviewServer(t)
	ctx := context.Background()
	setting := instances.NetworkPolicySetting{Mode: "restricted", AgentEgress: "restricted", IngressFrom: []instances.NetworkPolicyPeer{}}
	if err := ts.agentSettings.SetNetworkPolicySetting(ctx, setting); err != nil {
		t.Fatal(err)
	}
	spec := instances.StoredSpec{Name: "preview", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp", Owner: "local:alice", AgentType: instances.AgentOpenCode}
	if err := ts.store.Reserve(ctx, spec, "request"); err != nil {
		t.Fatal(err)
	}
	for ns, name := range map[string]string{spec.Namespace: "allow-exposed-ports", spec.Namespace + "-sandbox": "allow-sandbox-from-fleet-peers"} {
		if _, err := ts.k8s.CoreV1().Namespaces().Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: ns}}, metav1.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
		policy := &networkingv1.NetworkPolicy{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns}, Spec: networkingv1.NetworkPolicySpec{
			PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeIngress},
			Ingress:     []networkingv1.NetworkPolicyIngressRule{{From: []networkingv1.NetworkPolicyPeer{{NamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"kubernetes.io/metadata.name": "ingress"}}}}}},
		}}
		if _, err := ts.k8s.NetworkingV1().NetworkPolicies(ns).Create(ctx, policy, metav1.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	call := func(method, path, body string, handler http.HandlerFunc) map[string]*netdiagram.Diagram {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.SetPathValue("id", spec.ID)
		rec := httptest.NewRecorder()
		handler(rec, req.WithContext(withIdentity(ctx, Identity{Subject: "local:alice", Role: "user"}, "user")))
		if rec.Code != http.StatusOK {
			t.Fatalf("%s %s: %d %s", method, path, rec.Code, rec.Body.String())
		}
		var response struct {
			Diagrams map[string]*netdiagram.Diagram `json:"diagrams"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
			t.Fatal(err)
		}
		return response.Diagrams
	}
	saved := call(http.MethodGet, "/api/instances/"+spec.ID+"/network", "", ts.handleInstanceNetwork)
	preview := call(http.MethodPost, "/api/instances/"+spec.ID+"/network/preview", `{"egressPresets":[]}`, ts.handlePreviewInstanceNetwork)
	for _, role := range []string{"agent", "sandbox"} {
		if saved[role] == nil || preview[role] == nil {
			t.Fatalf("%s diagram missing: saved=%v preview=%v", role, saved[role], preview[role])
		}
		want, _ := json.Marshal(saved[role].In)
		got, _ := json.Marshal(preview[role].In)
		if !strings.Contains(string(want), `"value":"ingress"`) {
			t.Fatalf("%s: the saved diagram doesn't show the peer: %s", role, want)
		}
		if string(want) != string(got) {
			t.Fatalf("%s ingress changed in the preview\nsaved   %s\npreview %s", role, want, got)
		}
	}
}
