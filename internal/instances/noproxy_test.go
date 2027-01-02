package instances

import (
	"context"
	"encoding/json"
	"reflect"
	"slices"
	"testing"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	k8sfake "k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/rest"
	ctrlclient "sigs.k8s.io/controller-runtime/pkg/client"
	ctrlfake "sigs.k8s.io/controller-runtime/pkg/client/fake"
)

type countingPresetClient struct {
	ctrlclient.Client
	listCalls int
}

func (c *countingPresetClient) List(ctx context.Context, list ctrlclient.ObjectList, options ...ctrlclient.ListOption) error {
	if _, ok := list.(*v1alpha1.EgressPresetList); ok {
		c.listCalls++
	}
	return c.Client.List(ctx, list, options...)
}

func TestEffectiveNoProxySharesPresetListWithinInstanceList(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := v1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	base := ctrlfake.NewClientBuilder().WithScheme(scheme).WithObjects(
		&v1alpha1.EgressPreset{ObjectMeta: metav1.ObjectMeta{Namespace: "defs", Name: "chosen"}, Spec: v1alpha1.EgressPresetSpec{Attach: "optional", NoProxy: []string{"registry.example"}}},
	).Build()
	definitions := &countingPresetClient{Client: base}
	p := &Provisioner{cfg: ProvisionerConfig{ClusterDomain: "corp.local"}, definitionClient: definitions, definitionNS: "defs"}
	ctx := withEgressPresetListCache(context.Background())
	for _, spec := range []StoredSpec{{EgressPresets: []string{"chosen"}}, {EgressPresets: []string{"chosen"}}} {
		if _, err := p.EffectiveNoProxy(ctx, spec); err != nil {
			t.Fatal(err)
		}
	}
	if definitions.listCalls != 1 {
		t.Fatalf("preset lists during one instance list = %d, want 1", definitions.listCalls)
	}
}

func TestValidateNoProxyEntries(t *testing.T) {
	for _, entry := range []string{"github.com", ".example.org", "127.0.0.1", "2001:db8::1"} {
		if err := ValidateNoProxyEntries([]string{entry}); err != nil {
			t.Errorf("valid entry %q rejected: %v", entry, err)
		}
	}
	for _, entry := range []string{"", "*.example.org", "example.org:443", "https://example.org", "10.0.0.0/8", "a.example,b.example", "bad host", ".192.0.2.1"} {
		if err := ValidateNoProxyEntries([]string{entry}); err == nil {
			t.Errorf("invalid entry %q accepted", entry)
		}
	}
	if err := ValidateNoProxyEntries(make([]string, 33)); err == nil {
		t.Fatal("accepted more than 32 entries")
	}
}

func TestEffectiveNoProxyFiltersAndIncludesEffectivePresetSources(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := v1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	direct := &v1alpha1.EgressPreset{ObjectMeta: metav1.ObjectMeta{Namespace: "defs", Name: "direct"}, Spec: v1alpha1.EgressPresetSpec{Attach: "optional", NoProxy: []string{"ignored.example"}, Egress: []networkingv1.NetworkPolicyEgressRule{
		{To: []networkingv1.NetworkPolicyPeer{{IPBlock: &networkingv1.IPBlock{CIDR: "0.0.0.0/0"}}}},
		{To: []networkingv1.NetworkPolicyPeer{{IPBlock: &networkingv1.IPBlock{CIDR: "::/0"}}}},
	}}}
	build := &v1alpha1.EgressPreset{ObjectMeta: metav1.ObjectMeta{Namespace: "defs", Name: "build-private"}, Spec: v1alpha1.EgressPresetSpec{Attach: "optional", NoProxy: []string{"registry.example"}}}
	buildDirect := &v1alpha1.EgressPreset{ObjectMeta: metav1.ObjectMeta{Namespace: "defs", Name: "build-direct"}, Spec: direct.Spec}
	definitionClient := ctrlfake.NewClientBuilder().WithScheme(scheme).WithObjects(direct, build, buildDirect).Build()
	proxy := &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Namespace: "agenthive", Name: "agenthive-egress-proxy"}, Spec: appsv1.DeploymentSpec{Template: corev1.PodTemplateSpec{Spec: corev1.PodSpec{Containers: []corev1.Container{{Args: []string{"--blocked-cidrs=8.8.8.0/24"}}}}}}}
	p := &Provisioner{cfg: ProvisionerConfig{AgentHiveNamespace: "agenthive", ClusterDomain: "corp.local"}, k8s: k8sfake.NewSimpleClientset(proxy), definitionClient: definitionClient, definitionNS: "defs"}
	p.networkPolicySetting.Store(&NetworkPolicySetting{EgressProxyMode: "required"})
	p.networkPolicyInitialized.Store(true)
	got, err := p.EffectiveNoProxy(context.Background(), StoredSpec{
		EgressPresets: []string{"direct"}, LLMBaseURL: "https://8.8.8.8/v1",
		Capabilities: map[string]json.RawMessage{"buildkit": json.RawMessage(`{"buildEgressPresets":["build-private","build-direct"]}`)},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"8.8.8.8", "registry.example"} {
		if !slices.Contains(got, want) {
			t.Errorf("NO_PROXY %v lacks %q", got, want)
		}
	}
	for _, excluded := range []string{"ignored.example", "build-direct"} {
		if slices.Contains(got, excluded) {
			t.Errorf("NO_PROXY %v unexpectedly includes %q", got, excluded)
		}
	}
}

func TestEffectiveNoProxyMergesBaseOwnerAndEffectivePresets(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := v1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	definitionClient := ctrlfake.NewClientBuilder().WithScheme(scheme).WithObjects(
		&v1alpha1.EgressPreset{ObjectMeta: metav1.ObjectMeta{Namespace: "defs", Name: "chosen"}, Spec: v1alpha1.EgressPresetSpec{Attach: "optional", NoProxy: []string{"registry.internal"}}},
		&v1alpha1.EgressPreset{ObjectMeta: metav1.ObjectMeta{Namespace: "defs", Name: "required"}, Spec: v1alpha1.EgressPresetSpec{Attach: "required", NoProxy: []string{".private.example"}}},
		&v1alpha1.EgressPreset{ObjectMeta: metav1.ObjectMeta{Namespace: "defs", Name: "other"}, Spec: v1alpha1.EgressPresetSpec{Attach: "optional", NoProxy: []string{"unused.example"}}},
	).Build()
	p := &Provisioner{cfg: ProvisionerConfig{ClusterDomain: "corp.local"}, restConfig: &rest.Config{Host: "https://192.0.2.10:6443"}, definitionClient: definitionClient, definitionNS: "defs"}
	got, err := p.EffectiveNoProxy(context.Background(), StoredSpec{EgressPresets: []string{"chosen"}, NoProxy: []string{"owner.local", "LOCALHOST"}})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{".corp.local", ".private.example", ".svc", "127.0.0.1", "192.0.2.10", "::1", "localhost", "owner.local", "registry.internal"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("EffectiveNoProxy() = %v, want %v", got, want)
	}
}
