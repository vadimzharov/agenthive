package netdiagram

import (
	"net/netip"
	"reflect"
	"strings"
	"testing"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/egresspolicy"
	"github.com/vadimzharov/agenthive/internal/egresspresetseeds"
	"github.com/vadimzharov/agenthive/internal/egressrequirements"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/intstr"
)

func TestAnalyzeEgressOpenAndRestrictedPolicies(t *testing.T) {
	open := AnalyzeEgress(EgressInput{})
	if len(open) != 8 || open[0].ID != "internet" || open[0].State != StateAllowed {
		t.Fatalf("open diagram = %#v", open)
	}
	policy := &networkingv1.NetworkPolicy{ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{egresspolicy.PresetLabel: "test"}}, Spec: networkingv1.NetworkPolicySpec{PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeEgress}, Egress: []networkingv1.NetworkPolicyEgressRule{{To: []networkingv1.NetworkPolicyPeer{{IPBlock: &networkingv1.IPBlock{CIDR: "0.0.0.0/0"}}}}}}}
	got := AnalyzeEgress(EgressInput{Policies: []*networkingv1.NetworkPolicy{policy}})
	if got[0].State != StateAllowed || got[1].State != StateAllowed || got[2].State != StateAllowed {
		t.Fatalf("IPv4-only policy states = %s, %s, %s", got[0].State, got[1].State, got[2].State)
	}
	if got[3].State != StateAllowed {
		t.Fatalf("IPv4-only cluster state without known pod range = %s", got[3].State)
	}
}

func TestAddressFamiliesControlPublicPrivateAndMetadataCoverage(t *testing.T) {
	policy := &networkingv1.NetworkPolicy{ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{egresspolicy.PresetLabel: "wide-v4"}}, Spec: networkingv1.NetworkPolicySpec{PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeEgress}, Egress: []networkingv1.NetworkPolicyEgressRule{{To: []networkingv1.NetworkPolicyPeer{{IPBlock: &networkingv1.IPBlock{CIDR: "0.0.0.0/0"}}}}}}}
	lines := AnalyzeEgress(EgressInput{Policies: []*networkingv1.NetworkPolicy{policy}, AddressFamilies: []AddressFamily{AddressFamilyIPv4}})
	for _, line := range lines {
		if line.ID == "internet" || line.ID == "private" || line.ID == "metadata" {
			if line.State != StateAllowed {
				t.Errorf("IPv4-only %s=%s", line.ID, line.State)
			}
		}
	}
	lines = AnalyzeEgress(EgressInput{Policies: []*networkingv1.NetworkPolicy{policy}, AddressFamilies: []AddressFamily{AddressFamilyIPv4, AddressFamilyIPv6}})
	for _, line := range lines {
		if line.ID == "internet" && line.State != StatePartly {
			t.Errorf("dual-stack internet=%s", line.State)
		}
	}
}

func TestIPv4AllRouteOpensClusterWhenPodRangesAreUnknown(t *testing.T) {
	policy := &networkingv1.NetworkPolicy{ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{egresspolicy.PresetLabel: "wide-v4"}}, Spec: networkingv1.NetworkPolicySpec{PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeEgress}, Egress: []networkingv1.NetworkPolicyEgressRule{{To: []networkingv1.NetworkPolicyPeer{{IPBlock: &networkingv1.IPBlock{CIDR: "0.0.0.0/0"}}}}}}}
	lines := AnalyzeEgress(EgressInput{Policies: []*networkingv1.NetworkPolicy{policy}, AddressFamilies: []AddressFamily{AddressFamilyIPv4}})
	for _, line := range lines {
		if line.ID == "cluster" {
			if line.State != StateAllowed {
				t.Fatalf("cluster=%s, want allowed when private IPv4 addresses are fully open", line.State)
			}
			return
		}
	}
	t.Fatal("cluster line missing")
}

func TestClusterMergesNamespaceAndPodRangeAccessWithoutLoweringAllowed(t *testing.T) {
	makePolicy := func(peer networkingv1.NetworkPolicyPeer) *networkingv1.NetworkPolicy {
		return &networkingv1.NetworkPolicy{ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{egresspolicy.PresetLabel: "sample"}}, Spec: networkingv1.NetworkPolicySpec{PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeEgress}, Egress: []networkingv1.NetworkPolicyEgressRule{{To: []networkingv1.NetworkPolicyPeer{peer}}}}}
	}
	peer := func(name string) networkingv1.NetworkPolicyPeer {
		return networkingv1.NetworkPolicyPeer{NamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"kubernetes.io/metadata.name": name}}}
	}
	cidr := networkingv1.NetworkPolicyPeer{IPBlock: &networkingv1.IPBlock{CIDR: "10.42.1.0/24"}}
	cases := []struct {
		name   string
		peer   networkingv1.NetworkPolicyPeer
		want   State
		places int
	}{
		{"specific namespace plus partial pod range", peer("litellm"), StatePartly, 2},
		{"all namespaces stay allowed", networkingv1.NetworkPolicyPeer{NamespaceSelector: &metav1.LabelSelector{}}, StateAllowed, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			lines := AnalyzeEgress(EgressInput{Policies: []*networkingv1.NetworkPolicy{makePolicy(tc.peer), makePolicy(cidr)}, PodCIDRs: parsePrefixes("10.42.0.0/16")})
			for _, line := range lines {
				if line.ID == "cluster" {
					if line.State != tc.want || len(line.Places) != tc.places {
						t.Fatalf("cluster=%+v, want state=%s places=%d", line, tc.want, tc.places)
					}
					return
				}
			}
			t.Fatal("cluster line missing")
		})
	}
}

func TestSelectorPlacesExposeNamespaceAndPodLabelsAsFields(t *testing.T) {
	namespaceSelector := &metav1.LabelSelector{MatchLabels: map[string]string{"kubernetes.io/metadata.name": "hive-other", "team": "ml"}, MatchExpressions: []metav1.LabelSelectorRequirement{{Key: "tier", Operator: metav1.LabelSelectorOpIn, Values: []string{"backend", "worker"}}}}
	podSelector := &metav1.LabelSelector{MatchLabels: map[string]string{"app": "web"}}
	egressPolicy := &networkingv1.NetworkPolicy{ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{egresspolicy.PresetLabel: "selector"}}, Spec: networkingv1.NetworkPolicySpec{PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeEgress}, Egress: []networkingv1.NetworkPolicyEgressRule{{To: []networkingv1.NetworkPolicyPeer{{NamespaceSelector: namespaceSelector, PodSelector: podSelector}}}}}}
	for _, line := range AnalyzeEgress(EgressInput{Policies: []*networkingv1.NetworkPolicy{egressPolicy}}) {
		if line.ID == "cluster" {
			if len(line.Places) != 1 || line.Places[0].Namespace != "hive-other" || strings.Contains(line.Places[0].Value, "{") || !reflect.DeepEqual(line.Places[0].NamespaceLabels, []string{"team=ml", "tier in (backend, worker)"}) || !reflect.DeepEqual(line.Places[0].PodLabels, []string{"app=web"}) {
				t.Fatalf("egress selector place=%+v", line.Places)
			}
			break
		}
	}
	ingressPolicy := &networkingv1.NetworkPolicy{ObjectMeta: metav1.ObjectMeta{Name: "allow-exposed-ports"}, Spec: networkingv1.NetworkPolicySpec{PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeIngress}, Ingress: []networkingv1.NetworkPolicyIngressRule{{From: []networkingv1.NetworkPolicyPeer{{NamespaceSelector: namespaceSelector, PodSelector: podSelector}}}}}}
	for _, line := range AnalyzeIngress("hive-agent", "agenthive", "restricted", []*networkingv1.NetworkPolicy{ingressPolicy}, false, true) {
		if line.ID == "cluster" {
			if len(line.Places) != 1 || line.Places[0].Namespace != "hive-other" || !reflect.DeepEqual(line.Places[0].NamespaceLabels, []string{"team=ml", "tier in (backend, worker)"}) || !reflect.DeepEqual(line.Places[0].PodLabels, []string{"app=web"}) {
				t.Fatalf("ingress selector place=%+v", line.Places)
			}
			return
		}
	}
	t.Fatal("cluster ingress line missing")
}

func TestAnalyzeIngressEmptyNamespaceSelectorAllowsAllNamespaces(t *testing.T) {
	policy := &networkingv1.NetworkPolicy{ObjectMeta: metav1.ObjectMeta{Name: "allow-exposed-ports"}, Spec: networkingv1.NetworkPolicySpec{PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeIngress}, Ingress: []networkingv1.NetworkPolicyIngressRule{{From: []networkingv1.NetworkPolicyPeer{{NamespaceSelector: &metav1.LabelSelector{}}}}}}}
	got := AnalyzeIngress("agent", "agenthive", "restricted", []*networkingv1.NetworkPolicy{policy}, false, true)
	for _, id := range []string{"agents", "cluster", "others"} {
		var state State
		for _, line := range got {
			if line.ID == id {
				state = line.State
			}
		}
		if state != StateAllowed {
			t.Fatalf("%s state = %s", id, state)
		}
	}
}

func TestPolicyPortsKeepProtocolOnlyAndEndPort(t *testing.T) {
	end := int32(90)
	got := policyPorts([]networkingv1.NetworkPolicyPort{{Protocol: ptrProtocol(corev1.ProtocolUDP)}, {Protocol: ptrProtocol(corev1.ProtocolTCP), Port: ptrInt(80), EndPort: &end}})
	if len(got) != 2 || got[0] != "UDP" || got[1] != "TCP 80-90" {
		t.Fatalf("policy ports = %v", got)
	}
}

func TestCiliumAllNamespaceAndHostRulesOnlyAddReachability(t *testing.T) {
	policy := &networkingv1.NetworkPolicy{ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{egresspolicy.PresetLabel: "broad"}}, Spec: networkingv1.NetworkPolicySpec{PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeEgress}, Egress: []networkingv1.NetworkPolicyEgressRule{{To: []networkingv1.NetworkPolicyPeer{{NamespaceSelector: &metav1.LabelSelector{}}}}}}}
	cnp := &unstructured.Unstructured{Object: map[string]any{"metadata": map[string]any{"name": "host-rule", "labels": map[string]any{egresspolicy.PresetLabel: "host"}}, "spec": map[string]any{"egress": []any{map[string]any{"toFQDNs": []any{map[string]any{"matchName": "example.com"}}, "toPorts": []any{map[string]any{"ports": []any{map[string]any{"port": "443", "protocol": "TCP"}}}}}}}}}
	lines := AnalyzeEgress(EgressInput{Policies: []*networkingv1.NetworkPolicy{policy}, Cilium: []*unstructured.Unstructured{cnp}, HasCilium: true})
	states := map[string]Line{}
	for _, line := range lines {
		states[line.ID] = line
	}
	if states["cluster"].State != StateAllowed {
		t.Fatalf("all namespace selector cluster=%+v", states["cluster"])
	}
	if states["internet"].State != StatePartly || len(states["internet"].Places) != 1 || states["internet"].Places[0].Value != "example.com" {
		t.Fatalf("Cilium host reachability: %+v", states["internet"])
	}
}

func TestIngressPeerClassificationKeepsAgentsAndOtherAppsDistinct(t *testing.T) {
	policies := []*networkingv1.NetworkPolicy{{ObjectMeta: metav1.ObjectMeta{Name: "allow-exposed-ports"}, Spec: networkingv1.NetworkPolicySpec{PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeIngress}, Ingress: []networkingv1.NetworkPolicyIngressRule{{From: []networkingv1.NetworkPolicyPeer{{NamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"kubernetes.io/metadata.name": "hive-another"}}}}}}}}}
	lines := AnalyzeIngress("hive-agent", "agenthive", "restricted", policies, false, true)
	for _, line := range lines {
		if line.ID == "agents" && line.State != StatePartly || line.ID == "others" && line.State != StateBlocked {
			t.Fatalf("peer classification: %+v", lines)
		}
	}
}

func TestCustomCapabilityKubernetesTargetAndPortAreReported(t *testing.T) {
	policies, cnps, err := egresspolicy.BuildObjects(egresspolicy.Input{
		Namespace:        "agent",
		Capabilities:     []egressrequirements.Requirement{{Capability: "custom-control", Workload: egressrequirements.AgentWorkload, Target: egressrequirements.Target{Kind: egressrequirements.KubeAPIServerTarget}, Ports: []egressrequirements.Port{{Protocol: corev1.ProtocolTCP, Port: 6443}}}},
		KubeAPIServerIPs: parsePrefixes("192.0.2.10/32"),
		Cilium:           true,
	})
	if err != nil {
		t.Fatal(err)
	}
	lines := AnalyzeEgress(EgressInput{Policies: policies, Cilium: cnps, HasCilium: true})
	for _, line := range lines {
		if line.ID == "kubernetes" {
			if line.State != StateAllowed || len(line.Places) != 1 || len(line.Places[0].Ports) != 1 || line.Places[0].Ports[0] != "TCP 6443" {
				t.Fatalf("Kubernetes target line=%+v", line)
			}
			return
		}
	}
	t.Fatal("custom kube-apiserver capability was not reported")
}

func TestEmptyDestinationAndPortsOpensAddressClassesWithAndWithoutCilium(t *testing.T) {
	rule := networkingv1.NetworkPolicyEgressRule{}
	for _, cilium := range []bool{false, true} {
		policies, cnps, err := egresspolicy.BuildObjects(egresspolicy.Input{Namespace: "agent", Presets: map[string][]networkingv1.NetworkPolicyEgressRule{"all": {rule}}, Cilium: cilium})
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range AnalyzeEgress(EgressInput{Policies: policies, Cilium: cnps, HasCilium: cilium}) {
			if line.ID == "internet" || line.ID == "private" || line.ID == "metadata" {
				if line.State != StateAllowed || len(line.Places) != 0 {
					t.Errorf("cilium=%v %s=%+v", cilium, line.ID, line)
				}
			}
		}
	}
}

func TestAnalyzeIngressTaskHasNoReachablePorts(t *testing.T) {
	for _, line := range AnalyzeIngress("task", "agenthive", "open", nil, false, false) {
		if line.State != StateBlocked || line.Reason != "no-ports" {
			t.Fatalf("line = %#v", line)
		}
	}
}

func TestAddressStateExceptionsPortsAndUnionCoverage(t *testing.T) {
	policy := &networkingv1.NetworkPolicy{Spec: networkingv1.NetworkPolicySpec{PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeEgress}, Egress: []networkingv1.NetworkPolicyEgressRule{{To: []networkingv1.NetworkPolicyPeer{{IPBlock: &networkingv1.IPBlock{CIDR: "10.0.0.0/8", Except: []string{"10.0.0.0/9"}}}}}}}}
	state, _ := addressState(parsePrefixes("10.0.0.0/8"), []*networkingv1.NetworkPolicy{policy})
	if state != StatePartly {
		t.Fatalf("excepted half state = %s", state)
	}
	policy.Spec.Egress[0].To[0].IPBlock.Except = nil
	policy.Spec.Egress[0].Ports = []networkingv1.NetworkPolicyPort{{Port: ptrInt(443)}}
	state, places := addressState(parsePrefixes("10.0.0.0/8"), []*networkingv1.NetworkPolicy{policy})
	if state != StatePartly || len(places) == 0 || len(places[0].Ports) != 1 {
		t.Fatalf("port-limited state = %s, places=%v", state, places)
	}
	prefixes := parsePrefixes("2001:db8::/33", "2001:db8:8000::/33")
	if !prefixCovered(mustPrefix("2001:db8::/32"), prefixes) {
		t.Fatal("overlapping IPv6 prefixes did not cover target")
	}
}

func ptrProtocol(v corev1.Protocol) *corev1.Protocol { return &v }
func ptrInt(v int) *intstr.IntOrString               { value := intstr.FromInt(v); return &value }
func mustPrefix(value string) netip.Prefix {
	prefix, err := netip.ParsePrefix(value)
	if err != nil {
		panic(err)
	}
	return prefix
}

func TestPodCIDRIPBlockOpensClusterOnlyWithoutCilium(t *testing.T) {
	policy := &networkingv1.NetworkPolicy{ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{egresspolicy.PresetLabel: "test"}}, Spec: networkingv1.NetworkPolicySpec{PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeEgress}, Egress: []networkingv1.NetworkPolicyEgressRule{{To: []networkingv1.NetworkPolicyPeer{{IPBlock: &networkingv1.IPBlock{CIDR: "10.0.0.0/8"}}}}}}}
	cidrs := parsePrefixes("10.0.0.0/8")
	plain := AnalyzeEgress(EgressInput{Policies: []*networkingv1.NetworkPolicy{policy}, PodCIDRs: cidrs})
	if plain[3].State != StateAllowed {
		t.Fatalf("plain cluster state=%s", plain[3].State)
	}
	cilium := AnalyzeEgress(EgressInput{Policies: []*networkingv1.NetworkPolicy{policy}, PodCIDRs: cidrs, HasCilium: true})
	if cilium[3].State != StateBlocked {
		t.Fatalf("Cilium cluster state=%s", cilium[3].State)
	}
}

func TestAnalyzeIngressPeerStates(t *testing.T) {
	policy := func(from ...networkingv1.NetworkPolicyPeer) []*networkingv1.NetworkPolicy {
		return []*networkingv1.NetworkPolicy{{ObjectMeta: metav1.ObjectMeta{Name: "allow-exposed-ports"}, Spec: networkingv1.NetworkPolicySpec{PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeIngress}, Ingress: []networkingv1.NetworkPolicyIngressRule{{From: from}}}}}
	}
	cases := []struct {
		name                   string
		mode                   string
		from                   []networkingv1.NetworkPolicyPeer
		gateway                bool
		wantPublic, wantAgents State
	}{
		{"no peer problem", "restricted", nil, false, StateProblem, StateBlocked},
		{"one namespace", "restricted", []networkingv1.NetworkPolicyPeer{{NamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"kubernetes.io/metadata.name": "ingress"}}}}, false, StatePartly, StateBlocked},
		{"all namespaces", "restricted", []networkingv1.NetworkPolicyPeer{{NamespaceSelector: &metav1.LabelSelector{}}}, false, StatePartly, StateAllowed},
		{"ip block", "restricted", []networkingv1.NetworkPolicyPeer{{IPBlock: &networkingv1.IPBlock{CIDR: "203.0.113.0/24"}}}, false, StatePartly, StateBlocked},
		{"gateway only", "restricted-cilium", nil, true, StatePartly, StateBlocked},
		{"auth none effective open", "open", nil, false, StateAllowed, StateAllowed},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := AnalyzeIngress("agent", "hive-control", tc.mode, policy(tc.from...), tc.gateway, true)
			states := map[string]State{}
			for _, line := range got {
				states[line.ID] = line.State
			}
			if states["public"] != tc.wantPublic || states["agents"] != tc.wantAgents {
				t.Fatalf("public=%s agents=%s", states["public"], states["agents"])
			}
			if tc.name == "all namespaces" {
				for _, line := range got {
					if line.ID == "public" && (len(line.Places) != 1 || line.Places[0].Value != "all namespaces") {
						t.Fatalf("public places=%+v", line.Places)
					}
				}
			}
		})
	}
}

func TestBuiltInInternetOnlyMatchesPolicyClasses(t *testing.T) {
	preset := egresspresetseeds.Builtins("agenthive")[0]
	policies, _, err := egresspolicy.BuildObjects(egresspolicy.Input{Namespace: "agent", Presets: map[string][]networkingv1.NetworkPolicyEgressRule{preset.Name: preset.Spec.Egress}})
	if err != nil {
		t.Fatal(err)
	}
	lines := AnalyzeEgress(EgressInput{Policies: policies})
	states := map[string]State{}
	for _, line := range lines {
		states[line.ID] = line.State
	}
	if states["internet"] != StateAllowed || states["private"] != StateBlocked || states["metadata"] != StateBlocked {
		t.Fatalf("internet-only states: %#v", states)
	}
	for _, line := range lines {
		if line.ID == "internet" {
			if len(line.Places) != 0 {
				t.Fatalf("fully allowed internet line should not list partial places: %+v", line)
			}
			if len(line.Presets) == 0 || line.Presets[0] != "internet-only" || len(line.Rules) == 0 {
				t.Fatalf("internet provenance=%+v", line)
			}
		}
	}
}

func TestBuiltInUnrestrictedOpensClusterOnlyWithoutCilium(t *testing.T) {
	preset := egresspresetseeds.Builtins("agenthive")[1]
	policies, _, err := egresspolicy.BuildObjects(egresspolicy.Input{Namespace: "agent", Presets: map[string][]networkingv1.NetworkPolicyEgressRule{preset.Name: preset.Spec.Egress}})
	if err != nil {
		t.Fatal(err)
	}
	lines := AnalyzeEgress(EgressInput{Policies: policies})
	if lines[3].State != StateAllowed {
		t.Fatalf("cluster without Cilium=%s", lines[3].State)
	}
	lines = AnalyzeEgress(EgressInput{Policies: policies, HasCilium: true})
	if lines[3].State != StateBlocked {
		t.Fatalf("cluster with Cilium=%s", lines[3].State)
	}
}

func TestBuiltInPresetMatrixUsesGeneratedPolicies(t *testing.T) {
	builtins := egresspresetseeds.Builtins("agenthive")
	cases := []struct {
		name        string
		selected    []*v1alpha1.EgressPreset
		wantPrivate State
	}{
		{"internet only", []*v1alpha1.EgressPreset{builtins[0]}, StateBlocked},
		{"unrestricted", []*v1alpha1.EgressPreset{builtins[1]}, StateAllowed},
		{"both", builtins, StateAllowed},
	}
	for _, tc := range cases {
		for _, cilium := range []bool{false, true} {
			t.Run(tc.name+map[bool]string{false: "-standard", true: "-cilium"}[cilium], func(t *testing.T) {
				selected := map[string][]networkingv1.NetworkPolicyEgressRule{}
				for _, preset := range tc.selected {
					selected[preset.Name] = preset.Spec.Egress
				}
				policies, cnps, err := egresspolicy.BuildObjects(egresspolicy.Input{Namespace: "agent", SandboxNamespace: "agent-sandbox", BuildNamespace: "agent-build", Presets: selected, BuildPresets: selected, Cilium: cilium})
				if err != nil {
					t.Fatal(err)
				}
				for _, namespace := range []string{"agent", "agent-sandbox", "agent-build"} {
					nsPolicies := []*networkingv1.NetworkPolicy{}
					for _, p := range policies {
						if p.Namespace == namespace {
							nsPolicies = append(nsPolicies, p)
						}
					}
					nsCNP := []*unstructured.Unstructured{}
					for _, p := range cnps {
						if p.GetNamespace() == namespace {
							nsCNP = append(nsCNP, p)
						}
					}
					lines := AnalyzeEgress(EgressInput{Namespace: namespace, Policies: nsPolicies, Cilium: nsCNP, HasCilium: cilium})
					states := map[string]State{}
					for _, line := range lines {
						states[line.ID] = line.State
					}
					if states["private"] != tc.wantPrivate {
						t.Errorf("%s private=%s want %s", namespace, states["private"], tc.wantPrivate)
					}
					wantCluster := StateBlocked
					if tc.wantPrivate == StateAllowed {
						wantCluster = StateAllowed
					}
					if cilium && tc.name != "internet only" {
						wantCluster = StateBlocked
					}
					if states["cluster"] != wantCluster {
						t.Errorf("%s cluster=%s want %s", namespace, states["cluster"], wantCluster)
					}
				}
			})
		}
	}
}

func TestHostPresetAppearsOnlyInCiliumPolicyOutput(t *testing.T) {
	host := &v1alpha1.EgressPreset{ObjectMeta: metav1.ObjectMeta{Name: "github"}, Spec: v1alpha1.EgressPresetSpec{Attach: "optional", Hosts: []v1alpha1.EgressPresetHost{{Names: []string{"github.com", "*.githubusercontent.com"}, Ports: []networkingv1.NetworkPolicyPort{{Protocol: ptrProtocol(corev1.ProtocolTCP), Port: ptrInt(443)}}}}}}
	for _, cilium := range []bool{false, true} {
		selectedHosts := map[string][]v1alpha1.EgressPresetHost{}
		if cilium {
			selectedHosts[host.Name] = host.Spec.Hosts
		}
		policies, cnps, err := egresspolicy.BuildObjects(egresspolicy.Input{Namespace: "agent", Presets: map[string][]networkingv1.NetworkPolicyEgressRule{host.Name: host.Spec.Egress}, PresetHosts: selectedHosts, Cilium: cilium})
		if err != nil {
			t.Fatal(err)
		}
		lines := AnalyzeEgress(EgressInput{Policies: policies, Cilium: cnps, HasCilium: cilium})
		var internet Line
		for _, line := range lines {
			if line.ID == "internet" {
				internet = line
			}
		}
		if cilium && (internet.State != StatePartly || len(internet.Places) == 0 || internet.Places[0].Value != "github.com") {
			t.Fatalf("Cilium host line=%+v", internet)
		}
		if cilium && (!oracleCanReachCiliumHost("github.com", corev1.ProtocolTCP, 443, cnps) || !oracleCanReachCiliumHost("api.githubusercontent.com", corev1.ProtocolTCP, 443, cnps) || oracleCanReachCiliumHost("githubusercontent.com", corev1.ProtocolTCP, 443, cnps)) {
			t.Fatal("Cilium host policy did not match exact names, wildcard subdomains, and ports as expected")
		}
		if !cilium && internet.State != StateBlocked {
			t.Fatalf("host without Cilium internet=%s", internet.State)
		}
	}
}

func TestPresetThatOpensAgentHiveIsNotAnAlwaysAllowedLine(t *testing.T) {
	policy := &networkingv1.NetworkPolicy{
		ObjectMeta: metav1.ObjectMeta{Name: "allow-egress-preset-gateway", Labels: map[string]string{egresspolicy.PresetLabel: "gateway"}},
		Spec: networkingv1.NetworkPolicySpec{
			PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeEgress},
			Egress: []networkingv1.NetworkPolicyEgressRule{{
				To:    []networkingv1.NetworkPolicyPeer{{NamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"kubernetes.io/metadata.name": "agenthive"}}}},
				Ports: []networkingv1.NetworkPolicyPort{{Protocol: ptrProtocol(corev1.ProtocolTCP), Port: ptrInt(8080)}},
			}},
		},
	}
	cluster := State("")
	for _, line := range AnalyzeEgress(EgressInput{Namespace: "hive-a", AgentHiveNamespace: "agenthive", Policies: []*networkingv1.NetworkPolicy{policy}}) {
		if line.ID == "agenthive" {
			t.Fatalf("preset shown as a built-in connection: %+v", line)
		}
		if line.ID == "cluster" {
			cluster = line.State
		}
	}
	if cluster != StatePartly {
		t.Fatalf("cluster=%q, want partly", cluster)
	}
}

func TestClusterLineNamesOnlyThePresetsThatOpenIt(t *testing.T) {
	policy := func(name string, peer networkingv1.NetworkPolicyPeer) *networkingv1.NetworkPolicy {
		return &networkingv1.NetworkPolicy{
			ObjectMeta: metav1.ObjectMeta{Name: "allow-egress-preset-" + name, Labels: map[string]string{egresspolicy.PresetLabel: name}},
			Spec: networkingv1.NetworkPolicySpec{
				PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeEgress},
				Egress:      []networkingv1.NetworkPolicyEgressRule{{To: []networkingv1.NetworkPolicyPeer{peer}}},
			},
		}
	}
	policies := []*networkingv1.NetworkPolicy{
		policy("internet-only", networkingv1.NetworkPolicyPeer{IPBlock: &networkingv1.IPBlock{CIDR: "0.0.0.0/0", Except: []string{"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "100.64.0.0/10", "169.254.0.0/16"}}}),
		policy("gateway", networkingv1.NetworkPolicyPeer{NamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"kubernetes.io/metadata.name": "litellm"}}}),
		policy("pods", networkingv1.NetworkPolicyPeer{IPBlock: &networkingv1.IPBlock{CIDR: "10.0.0.0/8"}}),
	}
	for _, tt := range []struct {
		name   string
		cilium bool
		pods   []netip.Prefix
		want   string
	}{
		{"cilium", true, []netip.Prefix{netip.MustParsePrefix("10.246.0.0/24")}, "gateway"},
		{"no cilium", false, []netip.Prefix{netip.MustParsePrefix("10.246.0.0/24")}, "gateway,pods"},
		{"no cilium, unknown pod range", false, nil, "gateway"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			for _, line := range AnalyzeEgress(EgressInput{Namespace: "hive-a", AgentHiveNamespace: "agenthive", HasCilium: tt.cilium, PodCIDRs: tt.pods, Policies: policies}) {
				if line.ID == "cluster" && strings.Join(line.Presets, ",") != tt.want {
					t.Fatalf("presets=%v, want %s", line.Presets, tt.want)
				}
			}
		})
	}
}
