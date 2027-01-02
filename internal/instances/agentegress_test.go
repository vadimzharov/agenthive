package instances

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/egressrequirements"
	"github.com/vadimzharov/agenthive/internal/netdiagram"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	apiMeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/intstr"
	k8sfake "k8s.io/client-go/kubernetes/fake"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestMissingDirectInternetPresetIsSkipped(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := v1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	p := &Provisioner{}
	p.SetDefinitionClient(fake.NewClientBuilder().WithScheme(scheme).Build(), "agenthive")
	got, err := p.directInternetPresetNames(context.Background(), []string{"removed"})
	if err != nil || len(got) != 0 {
		t.Fatalf("missing preset result = %v, error = %v", got, err)
	}
}

func TestEgressPoliciesFailed(t *testing.T) {
	for _, tc := range []struct {
		name       string
		conditions []metav1.Condition
		want       bool
	}{
		{name: "missing", want: false},
		{name: "success", conditions: []metav1.Condition{{Type: "EgressPoliciesApplied", Status: metav1.ConditionTrue}}, want: false},
		{name: "failed", conditions: []metav1.Condition{{Type: "EgressPoliciesApplied", Status: metav1.ConditionFalse}}, want: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := egressPoliciesFailed(tc.conditions); got != tc.want {
				t.Fatalf("got %t, want %t", got, tc.want)
			}
		})
	}
}

func TestProxiedHostCapabilityDoesNotWarnWithoutCilium(t *testing.T) {
	requirement := egressrequirements.Requirement{Capability: "git", Target: egressrequirements.Target{Kind: egressrequirements.HostTarget, Host: "git.example"}}
	if shouldWarnUnappliedHostRequirement(requirement, false, true) {
		t.Fatal("proxied host capability should not be reported as unapplied without Cilium")
	}
	if !shouldWarnUnappliedHostRequirement(requirement, false, false) {
		t.Fatal("unproxied host capability should retain the existing no-Cilium warning")
	}
}

func TestPreviewUsesRestrictedPoliciesWhenEgressOpenAndProxyApplied(t *testing.T) {
	setting := &NetworkPolicySetting{AgentEgress: "open"}
	spec := StoredSpec{EgressProxyApplied: true}
	if !shouldApplyRestrictedEgress(setting, spec) {
		t.Fatal("proxied agent with Open egress must preview Restricted policies")
	}
}

func TestRemoveBuildkitdPolicyEgress(t *testing.T) {
	policy := &networkingv1.NetworkPolicy{
		ObjectMeta: metav1.ObjectMeta{Namespace: "hive-test-build", Name: "hive-test-buildkitd-network-policy"},
		Spec: networkingv1.NetworkPolicySpec{
			PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeIngress, networkingv1.PolicyTypeEgress},
			Ingress:     []networkingv1.NetworkPolicyIngressRule{{}},
			Egress:      []networkingv1.NetworkPolicyEgressRule{{}},
		},
	}
	kube := k8sfake.NewSimpleClientset(policy)
	p := NewProvisioner(kube, nil, nil, nil, nil, nil, nil, nil, ProvisionerConfig{}, nil)
	if err := p.removeBuildkitdPolicyEgress(context.Background(), policy.Namespace, policy.Name); err != nil {
		t.Fatal(err)
	}
	got, err := kube.NetworkingV1().NetworkPolicies(policy.Namespace).Get(context.Background(), policy.Name, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Spec.Egress) != 0 || len(got.Spec.PolicyTypes) != 1 || got.Spec.PolicyTypes[0] != networkingv1.PolicyTypeIngress {
		t.Fatalf("policy after patch = types %v, egress %v; want ingress only", got.Spec.PolicyTypes, got.Spec.Egress)
	}
	if len(got.Spec.Ingress) != 1 {
		t.Fatalf("ingress rules changed: %v", got.Spec.Ingress)
	}
}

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

func TestProxyPresetSelectionAndDefaults(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := v1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	openIPv4 := networkingv1.NetworkPolicyEgressRule{To: []networkingv1.NetworkPolicyPeer{{IPBlock: &networkingv1.IPBlock{CIDR: "0.0.0.0/0"}}}}
	openIPv6 := networkingv1.NetworkPolicyEgressRule{To: []networkingv1.NetworkPolicyPeer{{IPBlock: &networkingv1.IPBlock{CIDR: "::/0"}}}}
	direct := &v1alpha1.EgressPreset{ObjectMeta: metav1.ObjectMeta{Namespace: "agenthive", Name: "direct"}, Spec: v1alpha1.EgressPresetSpec{Attach: "default", Egress: []networkingv1.NetworkPolicyEgressRule{openIPv4, openIPv6}}}
	private := &v1alpha1.EgressPreset{ObjectMeta: metav1.ObjectMeta{Namespace: "agenthive", Name: "private"}, Spec: v1alpha1.EgressPresetSpec{Attach: "default", Egress: []networkingv1.NetworkPolicyEgressRule{{To: []networkingv1.NetworkPolicyPeer{{IPBlock: &networkingv1.IPBlock{CIDR: "10.0.0.0/8"}}}}}}}
	p := NewProvisioner(nil, nil, nil, nil, nil, nil, nil, nil, ProvisionerConfig{}, nil)
	p.SetDefinitionClient(fake.NewClientBuilder().WithScheme(scheme).WithObjects(direct, private).Build(), "agenthive")
	p.networkPolicySetting.Store(&NetworkPolicySetting{EgressProxyMode: "required"})
	p.networkPolicyInitialized.Store(true)
	if err := p.validateProxyPresetSelection(context.Background(), []string{"direct"}, "required"); err == nil {
		t.Fatal("required mode accepted a direct internet preset")
	}
	if err := p.validateProxyPresetSelection(context.Background(), []string{"direct"}, "default"); err != nil {
		t.Fatalf("default mode rejected direct preset: %v", err)
	}
	p.networkPolicySetting.Store(&NetworkPolicySetting{EgressProxyMode: "default"})
	if got, err := p.proxyPresetWarnings(context.Background(), StoredSpec{EgressPresets: []string{"direct"}, EgressProxy: boolPtr(true)}); err != nil || len(got) != 1 || got[0] != "direct" {
		t.Fatalf("proxy preset warnings = %v", got)
	}
	for _, tc := range []struct {
		name string
		spec StoredSpec
		want []string
	}{
		{name: "normal", spec: StoredSpec{EgressProxy: boolPtr(false)}, want: []string{"direct", "private"}},
		{name: "proxied", spec: StoredSpec{EgressProxy: boolPtr(true)}, want: []string{"private"}},
		{name: "applied", spec: StoredSpec{EgressProxyApplied: true}, want: []string{"private"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := p.defaultEgressPresetNamesForAgent(context.Background(), tc.spec, nil, "default")
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("defaults = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestTemplatePreflightRejectsDirectPresetWhenFleetModeWasNotLoaded(t *testing.T) {
	ctx := context.Background()
	p := newTestProvisionerWithVersion(t, "v1.31.0")
	if err := p.agentSettings.SetNetworkPolicySetting(ctx, NetworkPolicySetting{Mode: "open", AgentEgress: "open", EgressProxyMode: "required"}); err != nil {
		t.Fatal(err)
	}
	scheme := runtime.NewScheme()
	if err := v1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	direct := &v1alpha1.EgressPreset{ObjectMeta: metav1.ObjectMeta{Namespace: "agenthive", Name: "direct"}, Spec: v1alpha1.EgressPresetSpec{Attach: "optional", Egress: []networkingv1.NetworkPolicyEgressRule{
		{To: []networkingv1.NetworkPolicyPeer{{IPBlock: &networkingv1.IPBlock{CIDR: "0.0.0.0/0"}}}},
		{To: []networkingv1.NetworkPolicyPeer{{IPBlock: &networkingv1.IPBlock{CIDR: "::/0"}}}},
	}}}
	p.SetDefinitionClient(fake.NewClientBuilder().WithScheme(scheme).WithObjects(direct).Build(), "agenthive")
	selected := []string{"direct"}
	_, err := p.CheckCreateAvailableForTemplate(ctx, CreateRequest{Name: "template-check", AgentType: "opencode", Mode: "persistent", EgressPresets: &selected})
	var presetErr EgressPresetSelectionError
	if !errors.As(err, &presetErr) {
		t.Fatalf("template preflight error = %v, want direct preset rejection", err)
	}
}

func TestBuildkitClientEgressRequirement(t *testing.T) {
	req := buildkitClientEgressRequirement("hive-test")
	if req.Capability != "buildkit" || req.Workload != "agent" {
		t.Fatalf("requirement source = %q/%q, want buildkit/agent", req.Capability, req.Workload)
	}
	if got := req.Target.NamespaceSelector.MatchLabels["kubernetes.io/metadata.name"]; got != "hive-test-build" {
		t.Fatalf("namespace selector = %q", got)
	}
	if got := req.Target.PodSelector.MatchLabels["app"]; got != "hive-test-buildkitd" {
		t.Fatalf("pod selector = %q", got)
	}
	if len(req.Ports) != 1 || req.Ports[0].Protocol != corev1.ProtocolTCP || req.Ports[0].Port != 1234 {
		t.Fatalf("ports = %#v, want TCP/1234", req.Ports)
	}
}

func TestSelectedBuildEgressPresetsIncludesRulesAndHosts(t *testing.T) {
	preset := v1alpha1.EgressPreset{
		ObjectMeta: metav1.ObjectMeta{Name: "build-internet"},
		Spec: v1alpha1.EgressPresetSpec{
			Egress: []networkingv1.NetworkPolicyEgressRule{{}},
			Hosts:  []v1alpha1.EgressPresetHost{{Names: []string{"registry.example.test"}}},
		},
	}
	rules, hosts := selectedBuildEgressPresets([]string{"build-internet"}, []v1alpha1.EgressPreset{preset}, true)
	if len(rules["build-internet"]) != 1 || len(hosts["build-internet"]) != 1 {
		t.Fatalf("selected build preset rules/hosts = %#v / %#v", rules, hosts)
	}
	withoutCiliumRules, withoutCiliumHosts := selectedBuildEgressPresets([]string{"build-internet"}, []v1alpha1.EgressPreset{preset}, false)
	if len(withoutCiliumRules["build-internet"]) != 1 || len(withoutCiliumHosts) != 0 {
		t.Fatalf("without-Cilium build rules/hosts = %#v / %#v", withoutCiliumRules, withoutCiliumHosts)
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

// An agent without presets gets an empty list: null is refused as "must be an
// array of names" (#1285).
func TestDefaultChildEgressPresetsWithoutPresetsIsEmptyList(t *testing.T) {
	for name, tc := range map[string]struct {
		presets      []string
		config, want string
	}{
		"nil presets":        {nil, `{"maxChildren":3}`, `[]`},
		"empty presets":      {[]string{}, `{"maxChildren":3}`, `[]`},
		"client's null kept": {nil, `{"childEgressPresets":null}`, `null`},
		"client's list kept": {[]string{"parent"}, `{"childEgressPresets":["child"]}`, `["child"]`},
	} {
		t.Run(name, func(t *testing.T) {
			spec := StoredSpec{EgressPresets: tc.presets, Capabilities: map[string]json.RawMessage{"agenthive-access": json.RawMessage(tc.config)}}
			defaultChildEgressPresets(&spec)
			var got map[string]json.RawMessage
			if err := json.Unmarshal(spec.Capabilities["agenthive-access"], &got); err != nil {
				t.Fatal(err)
			}
			if string(got["childEgressPresets"]) != tc.want {
				t.Errorf("childEgressPresets = %s, want %s", got["childEgressPresets"], tc.want)
			}
		})
	}
}

func TestReconcileAllAndRetryFailedAgentEgress(t *testing.T) {
	ctx := context.Background()
	kube := k8sfake.NewSimpleClientset()
	store := NewStore(kube, newFakeDynamic(), "agenthive")
	for _, id := range []string{"healthyaaaaa", "failedbbbbbb"} {
		if err := store.Reserve(ctx, StoredSpec{Name: id, ID: id, Namespace: instanceNamespace(id)}, "r-"+id); err != nil {
			t.Fatal(err)
		}
	}
	setCondition := func(id string, status metav1.ConditionStatus, reason string) {
		t.Helper()
		if err := store.UpdateStatus(ctx, id, func(s *v1alpha1.AgentInstanceStatus) {
			apiMeta.SetStatusCondition(&s.Conditions, metav1.Condition{Type: "EgressPoliciesApplied", Status: status, Reason: reason})
		}); err != nil {
			t.Fatal(err)
		}
	}
	reason := func(id string) string {
		t.Helper()
		spec, err := store.GetByID(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if c := apiMeta.FindStatusCondition(spec.Conditions, "EgressPoliciesApplied"); c != nil {
			return c.Reason
		}
		return ""
	}
	setCondition("healthyaaaaa", metav1.ConditionTrue, "Earlier")
	setCondition("failedbbbbbb", metav1.ConditionFalse, "ApplyFailed")
	p := NewProvisioner(kube, nil, nil, nil, nil, nil, nil, nil, ProvisionerConfig{}, nil)
	p.store = store

	if failures := p.RetryFailedAgentEgress(ctx); len(failures) != 0 {
		t.Fatalf("retry failures: %v", failures)
	}
	if got := reason("failedbbbbbb"); got != "Reconciled" {
		t.Fatalf("failed agent after retry: reason %q, want Reconciled", got)
	}
	if got := reason("healthyaaaaa"); got != "Earlier" {
		t.Fatalf("retry touched a healthy agent: reason %q", got)
	}

	if failures := p.ReconcileAllAgentEgress(ctx); len(failures) != 0 {
		t.Fatalf("reconcile failures: %v", failures)
	}
	if got := reason("healthyaaaaa"); got != "Reconciled" {
		t.Fatalf("preset change did not reach a healthy agent: reason %q", got)
	}
}

func TestDiagramAnalyzerSeesAppliedRequiredDefaultOptionalAndHostPolicies(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := v1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	makePreset := func(name, attach, cidr string, hosts []v1alpha1.EgressPresetHost) *v1alpha1.EgressPreset {
		rules := []networkingv1.NetworkPolicyEgressRule{}
		if cidr != "" {
			rules = append(rules, networkingv1.NetworkPolicyEgressRule{To: []networkingv1.NetworkPolicyPeer{{IPBlock: &networkingv1.IPBlock{CIDR: cidr}}}})
		}
		return &v1alpha1.EgressPreset{ObjectMeta: metav1.ObjectMeta{Namespace: "agenthive", Name: name}, Spec: v1alpha1.EgressPresetSpec{Attach: attach, Egress: rules, Hosts: hosts}}
	}
	protocol := corev1.ProtocolTCP
	port := intstr.FromInt(443)
	host := v1alpha1.EgressPresetHost{Names: []string{"github.com"}, Ports: []networkingv1.NetworkPolicyPort{{Protocol: &protocol, Port: &port}}}
	presets := []*v1alpha1.EgressPreset{makePreset("required-net", "required", "10.0.0.0/8", nil), makePreset("default-net", "default", "172.16.0.0/12", nil), makePreset("optional-net", "optional", "192.168.0.0/16", nil), makePreset("host-net", "optional", "", []v1alpha1.EgressPresetHost{host})}
	for _, cilium := range []bool{false, true} {
		t.Run(map[bool]string{false: "without-cilium", true: "with-cilium"}[cilium], func(t *testing.T) {
			kube := k8sfake.NewSimpleClientset(&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "agent-sandbox"}})
			objects := make([]client.Object, 0, len(presets))
			for _, preset := range presets {
				objects = append(objects, preset)
			}
			p := NewProvisioner(kube, nil, nil, nil, nil, nil, nil, nil, ProvisionerConfig{}, nil)
			p.SetDefinitionClient(fake.NewClientBuilder().WithScheme(scheme).WithObjects(objects...).Build(), "agenthive")
			p.ciliumCRDExists.Store(cilium)
			spec := StoredSpec{ID: "test", Namespace: "agent", EgressPresets: []string{"default-net", "optional-net", "host-net"}, Capabilities: map[string]json.RawMessage{"buildkit": json.RawMessage(`{"buildEgressPresets":[]}`)}}
			policies, cnps, err := p.buildEgressPolicyObjects(context.Background(), spec, spec.EgressPresets)
			if err != nil {
				t.Fatal(err)
			}
			for _, namespace := range []string{"agent", "agent-sandbox"} {
				local := []*networkingv1.NetworkPolicy{}
				for _, policy := range policies {
					if policy.Namespace == namespace {
						local = append(local, policy)
					}
				}
				localCNP := []*unstructured.Unstructured{}
				for _, policy := range cnps {
					if policy.GetNamespace() == namespace {
						localCNP = append(localCNP, policy)
					}
				}
				lines := netdiagram.AnalyzeEgress(netdiagram.EgressInput{Namespace: namespace, Policies: local, Cilium: localCNP, HasCilium: cilium})
				found := false
				for _, line := range lines {
					if line.ID == "private" {
						found = true
						want := map[string]bool{"required-net": false, "default-net": false, "optional-net": false}
						for _, name := range line.Presets {
							if _, ok := want[name]; ok {
								want[name] = true
							}
						}
						if !want["required-net"] || !want["default-net"] || !want["optional-net"] {
							t.Errorf("%s private presets=%v", namespace, line.Presets)
						}
					}
				}
				if !found {
					t.Errorf("%s private line missing", namespace)
				}
			}
			internet := netdiagram.AnalyzeEgress(netdiagram.EgressInput{Namespace: "agent", Policies: policies, Cilium: cnps, HasCilium: cilium})
			hostFound := false
			for _, line := range internet {
				if line.ID == "internet" {
					for _, place := range line.Places {
						if place.Kind == "host" && place.Value == "github.com" {
							hostFound = true
						}
					}
				}
			}
			if hostFound != cilium {
				t.Fatalf("host present=%t, Cilium=%t", hostFound, cilium)
			}
		})
	}
}

func TestEffectiveEgressPresetsUsesPolicyBuilderSelectionAndAttachOverrides(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := v1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	defs := fake.NewClientBuilder().WithScheme(scheme).WithObjects(
		&v1alpha1.EgressPreset{ObjectMeta: metav1.ObjectMeta{Namespace: "agenthive", Name: "required"}, Spec: v1alpha1.EgressPresetSpec{Attach: "required"}},
		&v1alpha1.EgressPreset{ObjectMeta: metav1.ObjectMeta{Namespace: "agenthive", Name: "default"}, Spec: v1alpha1.EgressPresetSpec{Attach: "default"}},
		&v1alpha1.EgressPreset{ObjectMeta: metav1.ObjectMeta{Namespace: "agenthive", Name: "optional"}, Spec: v1alpha1.EgressPresetSpec{Attach: "optional"}},
	).Build()
	p := NewProvisioner(nil, nil, nil, nil, nil, nil, nil, nil, ProvisionerConfig{}, nil)
	p.SetDefinitionClient(defs, "agenthive")
	spec := StoredSpec{EgressPresets: []string{"default", "optional"}}
	effective, err := p.EffectiveEgressPresets(context.Background(), spec)
	if err != nil {
		t.Fatal(err)
	}
	if len(effective) != 3 || effective[0].Name != "default" || effective[0].Source != "default" || effective[1].Name != "optional" || effective[1].Source != "chosen" || effective[2].Name != "required" || effective[2].Source != "required" {
		t.Fatalf("effective presets=%+v", effective)
	}
	preview, err := p.EffectiveEgressPresetsWithAttach(context.Background(), spec, map[string]string{"default": "optional"})
	if err != nil {
		t.Fatal(err)
	}
	if len(preview) != 3 || preview[0].Name != "default" || preview[0].Source != "chosen" {
		t.Fatalf("preview presets=%+v", preview)
	}
}

func TestEffectiveEgressPresets(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := v1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}

	required := &v1alpha1.EgressPreset{
		ObjectMeta: metav1.ObjectMeta{Namespace: "agenthive", Name: "req-preset"},
		Spec:       v1alpha1.EgressPresetSpec{Attach: "required", DisplayName: "Required Preset"},
	}
	defaultPreset := &v1alpha1.EgressPreset{
		ObjectMeta: metav1.ObjectMeta{Namespace: "agenthive", Name: "def-preset"},
		Spec:       v1alpha1.EgressPresetSpec{Attach: "default", DisplayName: "Default Preset"},
	}
	optional := &v1alpha1.EgressPreset{
		ObjectMeta: metav1.ObjectMeta{Namespace: "agenthive", Name: "opt-preset"},
		Spec:       v1alpha1.EgressPresetSpec{Attach: "optional", DisplayName: "Optional Preset"},
	}

	tests := []struct {
		name      string
		presets   []v1alpha1.EgressPreset
		agentList []string
		wantMap   map[string]string // name -> source
	}{
		{
			name:      "required always appears",
			presets:   []v1alpha1.EgressPreset{*required},
			agentList: nil,
			wantMap:   map[string]string{"req-preset": "required"},
		},
		{
			name:      "default kept in list",
			presets:   []v1alpha1.EgressPreset{*defaultPreset},
			agentList: []string{"def-preset"},
			wantMap:   map[string]string{"def-preset": "default"},
		},
		{
			name:      "default removed from list",
			presets:   []v1alpha1.EgressPreset{*defaultPreset},
			agentList: nil,
			wantMap:   nil,
		},
		{
			name:      "optional chosen",
			presets:   []v1alpha1.EgressPreset{*optional},
			agentList: []string{"opt-preset"},
			wantMap:   map[string]string{"opt-preset": "chosen"},
		},
		{
			name:      "optional not chosen",
			presets:   []v1alpha1.EgressPreset{*optional},
			agentList: nil,
			wantMap:   nil,
		},
		{
			name:      "all three with all selected",
			presets:   []v1alpha1.EgressPreset{*required, *defaultPreset, *optional},
			agentList: []string{"def-preset", "opt-preset"},
			wantMap:   map[string]string{"req-preset": "required", "def-preset": "default", "opt-preset": "chosen"},
		},
		{
			name:      "required plus default removed plus optional not chosen",
			presets:   []v1alpha1.EgressPreset{*required, *defaultPreset, *optional},
			agentList: nil,
			wantMap:   map[string]string{"req-preset": "required"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			objects := make([]client.Object, len(tc.presets))
			for i, p := range tc.presets {
				objects[i] = &p
			}
			c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(objects...).Build()
			p := NewProvisioner(nil, nil, nil, nil, nil, nil, nil, nil, ProvisionerConfig{}, nil)
			p.SetDefinitionClient(c, "agenthive")
			got, err := p.EffectiveEgressPresets(context.Background(), StoredSpec{EgressPresets: tc.agentList})
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != len(tc.wantMap) {
				t.Fatalf("got %d presets, want %d: %+v", len(got), len(tc.wantMap), got)
			}
			// Build map for order-independent comparison
			gotMap := make(map[string]string, len(got))
			for _, p := range got {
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

func TestEffectiveEgressPresetsReturnsReadError(t *testing.T) {
	// A client whose scheme doesn't know EgressPreset fails to list it.
	p := NewProvisioner(nil, nil, nil, nil, nil, nil, nil, nil, ProvisionerConfig{}, nil)
	p.SetDefinitionClient(fake.NewClientBuilder().WithScheme(runtime.NewScheme()).Build(), "agenthive")
	if got, err := p.EffectiveEgressPresets(context.Background(), StoredSpec{}); err == nil {
		t.Fatalf("got %v and no error for a failed read", got)
	}
}
