package apiserver

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strings"
	"testing"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/egresspolicy"
	"github.com/vadimzharov/agenthive/internal/egresspresetseeds"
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
	for _, key := range []string{"agentEgress", "cilium", "defaultBuildEgressPresets", "ownersMayChangeBuildEgress", "egressProxyMode", "egressProxyInstalled", "egressProxyRunning"} {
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
	if _, ok := response["egressProxy"]; !ok {
		t.Fatal("egress proxy state missing")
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

func TestInstanceProxyStateExplainsNoProxySourcesAndPending(t *testing.T) {
	ts := setupEgressPreviewServer(t)
	proxy := true
	spec := instances.StoredSpec{ID: "bcdfghjklmnp", Name: "proxy-state", Namespace: "hive-bcdfghjklmnp", EgressProxy: &proxy, NoProxy: []string{"model.example"}}
	state, err := ts.instanceProxyState(context.Background(), &instances.Instance{Spec: spec}, "optional")
	if err != nil {
		t.Fatal(err)
	}
	if state["effective"] != true || state["applied"] != false || state["pending"] != true {
		t.Fatalf("unexpected switch state: %#v", state)
	}
	entries := state["noProxy"].([]proxyNoProxyEntry)
	seen := map[string]string{}
	for _, entry := range entries {
		seen[entry.Value] = entry.Source
	}
	if seen[".svc"] != "agenthive" || seen["model.example"] != "agent" {
		t.Fatalf("unexpected noProxy sources: %#v", seen)
	}
}

func TestPreviewNoInternetReportsProxyRemovalCause(t *testing.T) {
	ts := setupEgressPreviewServer(t)
	yes := true
	inst := &instances.Instance{Spec: instances.StoredSpec{ID: "bcdfghjklmnp", Name: "agent", EgressProxy: &yes, EgressProxyApplied: true}}
	got, err := ts.previewNoInternet(context.Background(), []*instances.Instance{inst}, instances.NetworkPolicySetting{AgentEgress: "open", EgressProxyMode: "optional"}, instances.NetworkPolicySetting{AgentEgress: "restricted", EgressProxyMode: "off"}, map[string]string{}, nil)
	if err != nil || len(got) != 1 || got[0].ID != inst.Spec.ID {
		t.Fatalf("noInternet=%+v err=%v", got, err)
	}
	pending := &instances.Instance{Spec: instances.StoredSpec{ID: "pending", Name: "not-using-proxy", EgressProxy: &yes, EgressProxyApplied: false}}
	got, err = ts.previewNoInternet(context.Background(), []*instances.Instance{pending}, instances.NetworkPolicySetting{AgentEgress: "restricted", EgressProxyMode: "optional"}, instances.NetworkPolicySetting{AgentEgress: "restricted", EgressProxyMode: "off"}, map[string]string{}, nil)
	if err != nil || len(got) != 0 {
		t.Fatalf("pending agent should not be listed as losing current proxy access: %+v err=%v", got, err)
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
	diagram, err := networkSettingsPreviewDiagram(ts.provisioner, []netip.Prefix{netip.MustParsePrefix("10.42.0.0/16")}, "restricted", "restricted", nil, presets, false, "off")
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

func TestNetworkSettingsPreviewShowsProxyAndRequiredPresetSkip(t *testing.T) {
	ts := setupEgressPreviewServer(t)
	preset := egresspresetseeds.Builtins("agenthive")[0]
	preset.Spec.Attach = "required"
	diagram, err := networkSettingsPreviewDiagram(ts.provisioner, nil, "restricted", "restricted", nil, v1alpha1.EgressPresetList{Items: []v1alpha1.EgressPreset{*preset}}, false, "required")
	if err != nil {
		t.Fatal(err)
	}
	foundProxy, foundSkip := false, false
	for _, line := range diagram.Out {
		if line.ID == "internet" && line.Via == "proxy" && line.State == netdiagram.StateAllowed {
			foundProxy = true
		}
		if line.ID == "internet" && len(line.NotApplied) == 1 && line.NotApplied[0] == "internet-only" {
			foundSkip = true
		}
	}
	if !foundProxy || !foundSkip {
		t.Fatalf("preview did not explain proxied internet and skipped preset: %+v", diagram.Out)
	}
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

func TestEgressPresetPreviewAcceptsAttachOnlyAndNewPreset(t *testing.T) {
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
	// Agent without the preset in its list -- creating a new Default preset
	// does not add a policy for this agent (Default only applies when the
	// agent has it selected).
	spec := instances.StoredSpec{Name: "preview-agent", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp", Owner: "local:alice", AgentType: instances.AgentOpenCode}
	if err := ts.store.Reserve(context.Background(), spec, "request"); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/egress-presets/future/preview", strings.NewReader(`{"attach":"default"}`))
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
	// Default preset on a new agent should not affect existing agents
	// that don't have it in their list.
	if len(got.Affected) != 0 {
		t.Fatalf("expected no affected agents for new Default preset, got %+v", got)
	}
}

func TestInstanceNetworkEffectivePresetsMatchPolicies(t *testing.T) {
	ts := setupEgressPreviewServer(t)
	scheme := runtime.NewScheme()
	if err := v1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}

	required := &v1alpha1.EgressPreset{
		ObjectMeta: metav1.ObjectMeta{Namespace: ts.definitionNS, Name: "req-preset"},
		Spec:       v1alpha1.EgressPresetSpec{Attach: "required", DisplayName: "Required Preset"},
	}
	defaultPreset := &v1alpha1.EgressPreset{
		ObjectMeta: metav1.ObjectMeta{Namespace: ts.definitionNS, Name: "def-preset"},
		Spec:       v1alpha1.EgressPresetSpec{Attach: "default", DisplayName: "Default Preset"},
	}
	optional := &v1alpha1.EgressPreset{
		ObjectMeta: metav1.ObjectMeta{Namespace: ts.definitionNS, Name: "opt-preset"},
		Spec:       v1alpha1.EgressPresetSpec{Attach: "optional", DisplayName: "Optional Preset"},
	}

	tests := []struct {
		name      string
		agentList []string
		wantMap   map[string]string // name -> source
	}{
		{
			name:      "required only, agent has nothing",
			agentList: nil,
			wantMap:   map[string]string{"req-preset": "required"},
		},
		{
			name:      "default kept in agent list",
			agentList: []string{"def-preset"},
			wantMap:   map[string]string{"req-preset": "required", "def-preset": "default"},
		},
		{
			name:      "default removed from agent list",
			agentList: nil,
			wantMap:   map[string]string{"req-preset": "required"},
		},
		{
			name:      "optional chosen",
			agentList: []string{"opt-preset"},
			wantMap:   map[string]string{"req-preset": "required", "opt-preset": "chosen"},
		},
		{
			name:      "optional not chosen",
			agentList: nil,
			wantMap:   map[string]string{"req-preset": "required"},
		},
		{
			name:      "all selected",
			agentList: []string{"def-preset", "opt-preset"},
			wantMap:   map[string]string{"req-preset": "required", "def-preset": "default", "opt-preset": "chosen"},
		},
	}

	for idx, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			defClient := fake.NewClientBuilder().WithScheme(scheme).WithObjects(required, defaultPreset, optional).Build()
			ts.SetDefinitionClient(defClient)
			ts.provisioner.SetDefinitionClient(defClient, ts.definitionNS)

			// Use unique 12-char base32 ID per subtest (pattern: ^[bcdfghjklmnpqrstvwxz2456789]{12}$)
			b32chars := "bcdfghjklmnpqrstvwxz2456789"
			id := fmt.Sprintf("bcdfghjklm%c%c", b32chars[idx/30], b32chars[idx%30])
			ns := "hive-" + id

			spec := instances.StoredSpec{
				Name:          tc.name + "-agent",
				ID:            id,
				Namespace:     ns,
				Owner:         "local:alice",
				AgentType:     instances.AgentOpenCode,
				EgressPresets: tc.agentList,
			}
			if err := ts.store.Reserve(context.Background(), spec, "req-"+id); err != nil {
				t.Fatalf("reserve failed: %v", err)
			}
			// Verify the instance was stored
			_, err := ts.provisioner.GetStoredSpecByID(context.Background(), id)
			if err != nil {
				t.Fatalf("instance not found after reserve: %v", err)
			}

			req := httptest.NewRequest(http.MethodGet, "/api/instances/"+id+"/network", nil)
			req.SetPathValue("id", id)
			req = req.WithContext(withIdentity(context.Background(), Identity{Subject: "local:alice", Role: "user"}, "user"))
			rec := httptest.NewRecorder()
			ts.handleInstanceNetwork(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
			}

			var response struct {
				EffectivePresets []struct {
					Name        string `json:"name"`
					DisplayName string `json:"displayName"`
					Source      string `json:"source"`
				} `json:"effectivePresets"`
			}
			if err := json.NewDecoder(rec.Body).Decode(&response); err != nil {
				t.Fatal(err)
			}

			if len(response.EffectivePresets) != len(tc.wantMap) {
				t.Fatalf("got %d presets, want %d: %+v", len(response.EffectivePresets), len(tc.wantMap), response.EffectivePresets)
			}

			// Build map from name -> source for order-independent comparison
			gotMap := make(map[string]string, len(response.EffectivePresets))
			for _, p := range response.EffectivePresets {
				gotMap[p.Name] = p.Source
			}
			for wantName, wantSource := range tc.wantMap {
				if gotSrc, ok := gotMap[wantName]; !ok {
					t.Errorf("missing preset %q", wantName)
				} else if gotSrc != wantSource {
					t.Errorf("preset %q source = %q, want %q", wantName, gotSrc, wantSource)
				}
			}
		})
	}
}

func TestEgressPresetPreviewDefaultRemovedAgent(t *testing.T) {
	ts := newCatalogTestServer(t)
	if err := ts.agentSettings.SetNetworkPolicySetting(context.Background(), instances.NetworkPolicySetting{Mode: "open", AgentEgress: "restricted", IngressFrom: []instances.NetworkPolicyPeer{}}); err != nil {
		t.Fatal(err)
	}
	scheme := runtime.NewScheme()
	if err := v1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}

	// Existing Default preset
	defPreset := &v1alpha1.EgressPreset{
		ObjectMeta: metav1.ObjectMeta{Namespace: ts.definitionNS, Name: "def-preset"},
		Spec:       v1alpha1.EgressPresetSpec{Attach: "default", DisplayName: "Default Preset"},
	}
	defClient := fake.NewClientBuilder().WithScheme(scheme).WithObjects(defPreset).Build()
	ts.SetDefinitionClient(defClient)
	ts.provisioner.SetDefinitionClient(defClient, ts.definitionNS)

	// Agent that removed the Default preset (empty list)
	spec := instances.StoredSpec{
		Name:          "removed-default",
		ID:            "bcdfghjklmnp",
		Namespace:     "hive-bcdfghjklmnp",
		Owner:         "local:alice",
		AgentType:     instances.AgentOpenCode,
		EgressPresets: nil,
	}
	if err := ts.store.Reserve(context.Background(), spec, "request"); err != nil {
		t.Fatal(err)
	}

	// Preview changing Default → Optional: agent that removed it should not lose a policy
	req := httptest.NewRequest(http.MethodPost, "/api/egress-presets/def-preset/preview", strings.NewReader(`{"attach":"optional"}`))
	req.SetPathValue("name", "def-preset")
	rec := httptest.NewRecorder()
	ts.handlePreviewEgressPreset(rec, req)
	if rec.Code != 200 {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	var got struct {
		Affected []struct {
			Agent   egressPreviewAgent `json:"agent"`
			Added   []string           `json:"policiesAdded"`
			Removed []string           `json:"policiesRemoved"`
		} `json:"affectedAgents"`
		Warnings []string `json:"warnings"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Affected) != 0 {
		t.Fatalf("agent that removed Default preset should not be affected by Default→Optional, got %+v", got)
	}
}

func TestEgressPresetPreviewRequiredPoliciesRealName(t *testing.T) {
	ts := newCatalogTestServer(t)
	if err := ts.agentSettings.SetNetworkPolicySetting(context.Background(), instances.NetworkPolicySetting{Mode: "open", AgentEgress: "restricted", IngressFrom: []instances.NetworkPolicyPeer{}}); err != nil {
		t.Fatal(err)
	}
	scheme := runtime.NewScheme()
	if err := v1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}

	// Optional preset being changed to Required
	optPreset := &v1alpha1.EgressPreset{
		ObjectMeta: metav1.ObjectMeta{Namespace: ts.definitionNS, Name: "my-preset"},
		Spec:       v1alpha1.EgressPresetSpec{Attach: "optional", DisplayName: "My Preset"},
	}
	defClient := fake.NewClientBuilder().WithScheme(scheme).WithObjects(optPreset).Build()
	ts.SetDefinitionClient(defClient)
	ts.provisioner.SetDefinitionClient(defClient, ts.definitionNS)

	// Agent that does NOT have the preset selected
	spec := instances.StoredSpec{
		Name:          "no-preset",
		ID:            "bcdfghjklmnp",
		Namespace:     "hive-bcdfghjklmnp",
		Owner:         "local:alice",
		AgentType:     instances.AgentOpenCode,
		EgressPresets: nil,
	}
	if err := ts.store.Reserve(context.Background(), spec, "request"); err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/egress-presets/my-preset/preview", strings.NewReader(`{"attach":"required"}`))
	req.SetPathValue("name", "my-preset")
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
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Affected) != 1 || len(got.Affected[0].Added) != 1 {
		t.Fatalf("expected one agent with one policy added, got %+v", got)
	}
	// Policy name should be allow-egress-preset-<name>, not egress-allow-preset-<name>
	if got.Affected[0].Added[0] != "allow-egress-preset-my-preset" {
		t.Fatalf("policy name = %q, want allow-egress-preset-my-preset", got.Affected[0].Added[0])
	}
}

func TestNetworkPolicyPreviewModes(t *testing.T) {
	ts := setupEgressPreviewServer(t)
	preview := func(body string) int {
		rec := httptest.NewRecorder()
		ts.handlePreviewNetworkPolicy(rec, httptest.NewRequest(http.MethodPost, "/api/settings/network-policy/preview", strings.NewReader(body)))
		return rec.Code
	}
	if got := preview(`{"mode":"restricted-cilium","agentEgress":"open","ingressFrom":[]}`); got != 422 {
		t.Fatalf("restricted-cilium without the CRD: status=%d, want 422", got)
	}
	ts.provisioner.SetCiliumAvailableForTest(true)
	if got := preview(`{"mode":"restricted-cilium","agentEgress":"open","ingressFrom":[]}`); got != 200 {
		t.Fatalf("restricted-cilium with the CRD: status=%d, want 200", got)
	}
	if got := preview(`{"mode":"open","agentEgress":"restricted-cilium","ingressFrom":[]}`); got != 422 {
		t.Fatalf("restricted-cilium isn't an egress mode: status=%d, want 422", got)
	}
}

func TestNetworkPolicyPreviewDefaultNotInList(t *testing.T) {
	ts := setupEgressPreviewServer(t)
	scheme := runtime.NewScheme()
	if err := v1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}

	defPreset := &v1alpha1.EgressPreset{
		ObjectMeta: metav1.ObjectMeta{Namespace: ts.definitionNS, Name: "def-preset"},
		Spec:       v1alpha1.EgressPresetSpec{Attach: "default", DisplayName: "Default", Egress: []networkingv1.NetworkPolicyEgressRule{{To: []networkingv1.NetworkPolicyPeer{{IPBlock: &networkingv1.IPBlock{CIDR: "0.0.0.0/0"}}}}}},
	}
	defClient := fake.NewClientBuilder().WithScheme(scheme).WithObjects(defPreset).Build()
	ts.SetDefinitionClient(defClient)
	ts.provisioner.SetDefinitionClient(defClient, ts.definitionNS)

	// Agent with a non-empty preset list that does NOT include the Default preset.
	// When staying Restricted (not switching from Open), the Default preset is
	// not added because the agent's list is non-empty.
	spec := instances.StoredSpec{
		Name:          "removed-default",
		ID:            "bcdfghjklmnp",
		Namespace:     "hive-bcdfghjklmnp",
		Owner:         "local:alice",
		AgentType:     instances.AgentClaude,
		RepoURL:       "https://github.com/user/repo.git",
		EgressPresets: []string{"some-other-preset"},
	}
	if err := ts.store.Reserve(context.Background(), spec, "request"); err != nil {
		t.Fatal(err)
	}

	// Set current mode to Restricted so this is a "staying Restricted" scenario,
	// not "switching from Open to Restricted".
	if err := ts.agentSettings.SetNetworkPolicySetting(context.Background(), instances.NetworkPolicySetting{Mode: "open", AgentEgress: "restricted", IngressFrom: []instances.NetworkPolicyPeer{}}); err != nil {
		t.Fatal(err)
	}

	body := `{"mode":"open","agentEgress":"restricted","ingressFrom":[]}`
	req := httptest.NewRequest(http.MethodPost, "/api/settings/network-policy/preview", strings.NewReader(body))
	rec := httptest.NewRecorder()
	ts.handlePreviewNetworkPolicy(rec, req)
	if rec.Code != 200 {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	var got struct {
		Warnings []struct {
			Agent  egressPreviewAgent `json:"agent"`
			Reason string             `json:"reason"`
		} `json:"warnings"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	// Should get npm warning since no preset allows internet (Default not in list,
	// and agent's list is non-empty so Default isn't added)
	npmFound := false
	for _, w := range got.Warnings {
		if strings.Contains(w.Reason, "npm") {
			npmFound = true
		}
	}
	if !npmFound {
		t.Fatalf("expected npm warning for agent without Default preset, got warnings: %+v", got.Warnings)
	}
}

// The preview has to name exactly the policies the builder creates, and none
// while agent egress is Open.
func TestEgressPresetPreviewMatchesBuiltPolicies(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := v1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	hosts := []v1alpha1.EgressPresetHost{{Names: []string{"example.com"}}}
	policies, cnps, err := egresspolicy.BuildObjects(egresspolicy.Input{Namespace: "hive-x", Presets: map[string][]networkingv1.NetworkPolicyEgressRule{"my-preset": {}}, PresetHosts: map[string][]v1alpha1.EgressPresetHost{"my-preset": hosts}, Cilium: true})
	if err != nil {
		t.Fatal(err)
	}
	var np, cnp string
	for _, policy := range policies {
		if policy.Labels[egresspolicy.PresetLabel] == "my-preset" {
			np = policy.Name
		}
	}
	for _, policy := range cnps {
		if policy.GetLabels()[egresspolicy.PresetLabel] == "my-preset" {
			cnp = policy.GetName()
		}
	}
	if np == "" || cnp == "" {
		t.Fatalf("builder created no preset policies: %q %q", np, cnp)
	}

	for _, tc := range []struct {
		name, egress, attach, body string
		cilium                     bool
		list, added, removed       []string
	}{
		{name: "required with Cilium", egress: "restricted", attach: "optional", body: `{"attach":"required"}`, cilium: true, added: []string{np, cnp}},
		{name: "required without Cilium", egress: "restricted", attach: "optional", body: `{"attach":"required"}`, added: []string{np}},
		{name: "required to default, not in the list", egress: "restricted", attach: "required", body: `{"attach":"default"}`, cilium: true, removed: []string{np, cnp}},
		{name: "required to default, in the list", egress: "restricted", attach: "required", body: `{"attach":"default"}`, cilium: true, list: []string{"my-preset"}},
		{name: "host names removed", egress: "restricted", attach: "required", body: `{"spec":{"attach":"required"}}`, cilium: true, removed: []string{cnp}},
		{name: "egress open", egress: "open", attach: "optional", body: `{"attach":"required"}`, cilium: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ts := newCatalogTestServer(t)
			ts.provisioner.SetCiliumAvailableForTest(tc.cilium)
			if err := ts.agentSettings.SetNetworkPolicySetting(context.Background(), instances.NetworkPolicySetting{Mode: "open", AgentEgress: tc.egress, IngressFrom: []instances.NetworkPolicyPeer{}}); err != nil {
				t.Fatal(err)
			}
			preset := &v1alpha1.EgressPreset{ObjectMeta: metav1.ObjectMeta{Namespace: ts.definitionNS, Name: "my-preset"}, Spec: v1alpha1.EgressPresetSpec{Attach: tc.attach, Hosts: hosts}}
			definitions := fake.NewClientBuilder().WithScheme(scheme).WithObjects(preset).Build()
			ts.SetDefinitionClient(definitions)
			ts.provisioner.SetDefinitionClient(definitions, ts.definitionNS)
			spec := instances.StoredSpec{Name: "a", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp", Owner: "local:alice", AgentType: instances.AgentOpenCode, EgressPresets: tc.list}
			if err := ts.store.Reserve(context.Background(), spec, "request"); err != nil {
				t.Fatal(err)
			}
			req := httptest.NewRequest(http.MethodPost, "/api/egress-presets/my-preset/preview", strings.NewReader(tc.body))
			req.SetPathValue("name", "my-preset")
			rec := httptest.NewRecorder()
			ts.handlePreviewEgressPreset(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
			}
			var got struct {
				Affected []struct {
					Added   []string `json:"policiesAdded"`
					Removed []string `json:"policiesRemoved"`
				} `json:"affectedAgents"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
				t.Fatal(err)
			}
			var added, removed []string
			for _, agent := range got.Affected {
				added, removed = append(added, agent.Added...), append(removed, agent.Removed...)
			}
			if !slices.Equal(added, tc.added) || !slices.Equal(removed, tc.removed) {
				t.Fatalf("added=%v removed=%v, want %v and %v", added, removed, tc.added, tc.removed)
			}
		})
	}
}

// An agent keeps the names of deleted presets. They open nothing and must not
// break its Network tab while it uses the egress proxy.
func TestInstanceNetworkOfProxiedAgentWithDeletedPreset(t *testing.T) {
	ts := setupEgressPreviewServer(t)
	ctx := context.Background()
	scheme := runtime.NewScheme()
	if err := v1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	ts.definitionClient = fake.NewClientBuilder().WithScheme(scheme).Build()
	spec := instances.StoredSpec{Name: "proxied", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp", Owner: "local:alice", AgentType: instances.AgentOpenCode,
		Capabilities: map[string]json.RawMessage{"buildkit": json.RawMessage(`{"buildEgressPresets":["deleted"]}`)}}
	if err := ts.store.Reserve(ctx, spec, "request"); err != nil {
		t.Fatal(err)
	}
	if err := ts.store.UpdateStatus(ctx, spec.ID, func(status *v1alpha1.AgentInstanceStatus) { status.EgressProxyApplied = true }); err != nil {
		t.Fatal(err)
	}
	if _, err := ts.k8s.CoreV1().Namespaces().Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: spec.Namespace + "-build"}}, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/instances/"+spec.ID+"/network", nil)
	req.SetPathValue("id", spec.ID)
	rec := httptest.NewRecorder()
	ts.handleInstanceNetwork(rec, req.WithContext(withIdentity(ctx, Identity{Subject: "local:alice", Role: "user"}, "user")))
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	var response struct {
		Diagrams map[string]*netdiagram.Diagram `json:"diagrams"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	build := response.Diagrams["build"]
	if build == nil || len(build.Out) == 0 || build.Out[0].ID != "internet" || build.Out[0].Via != "proxy" || len(build.Out[0].NotApplied) != 0 {
		t.Fatalf("build diagram = %+v", build)
	}
}
