package instances

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"reflect"
	"strings"
	"testing"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/netdiagram"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	apiMeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/intstr"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
	"sigs.k8s.io/controller-runtime/pkg/client"
	fakeclient "sigs.k8s.io/controller-runtime/pkg/client/fake"
)

type failingPresetListClient struct {
	client.Client
	err error
}

func (c failingPresetListClient) List(context.Context, client.ObjectList, ...client.ListOption) error {
	return c.err
}

func TestCiliumDiscoveryTransitions(t *testing.T) {
	if !ciliumStateChanged(false, false, false) || ciliumStateChanged(true, true, true) || !ciliumStateChanged(true, true, false) {
		t.Fatal("Cilium discovery change detection is incorrect")
	}
	present := &metav1.APIResourceList{APIResources: []metav1.APIResource{{Name: "ciliumnetworkpolicies"}}}
	absent := &metav1.APIResourceList{APIResources: []metav1.APIResource{{Name: "ciliumendpoints"}}}
	available := false
	confirmed, next := ciliumDiscoveryState(present, nil, available)
	if !confirmed || !next {
		t.Fatal("present discovery did not enable Cilium")
	}
	available = next
	confirmed, next = ciliumDiscoveryState(nil, fmt.Errorf("temporary discovery error"), available)
	if confirmed || !next {
		t.Fatal("transient failure did not retain last known state")
	}
	available = next
	confirmed, next = ciliumDiscoveryState(absent, nil, available)
	if !confirmed || next {
		t.Fatal("confirmed absence did not disable Cilium")
	}
	available = next
	confirmed, next = ciliumDiscoveryState(present, nil, available)
	if !confirmed || !next {
		t.Fatal("restored discovery did not re-enable Cilium")
	}
}

func newTestProvisionerNP(t testing.TB, authMode, initialMode, _ string, ciliumCRD bool) (*Provisioner, *fake.Clientset) {
	t.Helper()
	client := fake.NewSimpleClientset()

	customKinds := map[schema.GroupVersionResource]string{agentInstanceGVR: "AgentInstanceList"}
	if ciliumCRD {
		customKinds[ciliumNetworkPolicyGVR] = "CiliumNetworkPolicyList"
	}
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), customKinds)

	store := NewStore(client, dyn, "agenthive")
	settings := NewAgentSettingsStore(client, "agenthive")
	settings.SetDefaultToolsImage("example.com/agent-tools", "v1")
	settings.SetDefaultRuntimeImage("example.com/agent-runtime", "v1")

	cfg := DefaultConfig()
	cfg.AuthMode = authMode
	cfg.NetworkPolicyMode = initialMode
	cfg.AgentHiveNamespace = "agenthive"

	p := &Provisioner{
		k8s:           client,
		dyn:           dyn,
		store:         store,
		agentSettings: settings,
		cfg:           cfg,
	}
	p.networkPolicySetting.Store(&NetworkPolicySetting{Mode: initialMode, IngressFrom: append([]NetworkPolicyPeer(nil), cfg.IngressFrom...)})

	if ciliumCRD {
		p.ciliumCRDExists.Store(true)
	}

	return p, client
}

func TestExposedPortsMode(t *testing.T) {
	cases := []struct {
		name       string
		authMode   string
		configured string
		want       string
	}{
		{"none + restricted → open", "none", "restricted", "open"},
		{"none + restricted-cilium → open", "none", "restricted-cilium", "open"},
		{"none + open → open", "none", "open", "open"},
		{"local + restricted → restricted", "local", "restricted", "restricted"},
		{"local + restricted-cilium → restricted-cilium", "local", "restricted-cilium", "restricted-cilium"},
		{"local + open → open", "local", "open", "open"},
		{"proxy + restricted → restricted", "proxy", "restricted", "restricted"},
		{"proxy + open → open", "proxy", "open", "open"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := exposedPortsMode(c.authMode, c.configured)
			if got != c.want {
				t.Errorf("got %q, want %q", got, c.want)
			}
		})
	}
}

func TestEffectiveEgressProxy(t *testing.T) {
	no, yes := false, true
	tests := []struct {
		mode      string
		requested *bool
		want      bool
	}{
		{"", nil, false}, {"", &yes, false}, {"", &no, false},
		{"off", nil, false}, {"off", &yes, false},
		{"optional", nil, false}, {"optional", &yes, true}, {"optional", &no, false},
		{"default", nil, true}, {"default", &yes, true}, {"default", &no, false},
		{"required", nil, true}, {"required", &yes, true}, {"required", &no, true},
	}
	for _, tt := range tests {
		if got := EffectiveEgressProxy(tt.mode, tt.requested); got != tt.want {
			t.Errorf("EffectiveEgressProxy(%q, %v) = %t, want %t", tt.mode, tt.requested, got, tt.want)
		}
	}
	if err := validateEgressProxyPreference("", &yes); err == nil {
		t.Fatal("empty fleet mode accepted an explicit proxy opt-in; empty must mean off")
	}
}

func TestNetworkPolicySettingsSeedOnceAndStoredWins(t *testing.T) {
	ctx := context.Background()
	p, _ := newTestProvisionerNP(t, "local", "restricted", "", false)
	p.cfg.IngressFrom = []NetworkPolicyPeer{{IPBlock: &networkingv1.IPBlock{CIDR: "192.0.2.0/24"}}}
	first, _, err := p.NetworkPolicySettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if first.Mode != "restricted" || len(first.IngressFrom) != 1 {
		t.Fatalf("seeded setting = %+v", first)
	}
	p.cfg.NetworkPolicyMode = "open"
	p.cfg.IngressFrom = nil
	second, _, err := p.NetworkPolicySettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if second.Mode != first.Mode || len(second.IngressFrom) != 1 {
		t.Fatalf("stored setting changed after chart defaults changed: %+v", second)
	}
}

func TestNetworkPolicySettingsSeedFromChartMode(t *testing.T) {
	for _, tc := range []struct {
		name string
		mode string
		want string
	}{
		{name: "empty mode defaults to open", want: "open"},
		{name: "chart mode is used", mode: "restricted-cilium", want: "restricted-cilium"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, _ := newTestProvisionerNP(t, "local", "open", "", false)
			p.cfg.NetworkPolicyMode = tc.mode
			got, _, err := p.NetworkPolicySettings(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if got.Mode != tc.want {
				t.Fatalf("mode=%q want %q", got.Mode, tc.want)
			}
		})
	}
}

func TestNetworkPolicyChartDriftWarningLoggedOnce(t *testing.T) {
	p, _ := newTestProvisionerNP(t, "local", "open", "", false)
	if err := p.agentSettings.SetNetworkPolicySetting(context.Background(), NetworkPolicySetting{Mode: "restricted"}); err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	original := log.Writer()
	log.SetOutput(&output)
	defer log.SetOutput(original)
	for i := 0; i < 2; i++ {
		if _, _, err := p.NetworkPolicySettings(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if got := strings.Count(output.String(), "chart values differ from the stored setting"); got != 1 {
		t.Fatalf("drift warning count=%d, want 1; logs=%s", got, output.String())
	}
}

func TestNetworkPolicySettingsReadDoesNotOverwritePutSnapshot(t *testing.T) {
	p, _ := newTestProvisionerNP(t, "local", "open", "", false)
	ctx := context.Background()
	if _, _, err := p.NetworkPolicySettings(ctx); err != nil {
		t.Fatal(err)
	}
	want := NetworkPolicySetting{Mode: "restricted", IngressFrom: []NetworkPolicyPeer{}}
	if _, _, err := p.SetNetworkPolicySettings(ctx, want); err != nil {
		t.Fatal(err)
	}
	got, _, err := p.NetworkPolicySettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got.Mode != want.Mode || p.networkPolicySetting.Load().Mode != want.Mode {
		t.Fatalf("GET changed PUT snapshot: got=%+v snapshot=%+v", got, p.networkPolicySetting.Load())
	}
}

func TestNetworkPolicySettingValidationErrors(t *testing.T) {
	ctx := context.Background()
	t.Run("unknown mode", func(t *testing.T) {
		p, _ := newTestProvisionerNP(t, "local", "open", "", false)
		_, _, err := p.SetNetworkPolicySettings(ctx, NetworkPolicySetting{Mode: "bogus"})
		var validation NetworkPolicyValidationError
		if !errors.As(err, &validation) {
			t.Fatalf("expected typed validation error, got %v", err)
		}
	})
	t.Run("unknown egress proxy mode", func(t *testing.T) {
		p, _ := newTestProvisionerNP(t, "local", "open", "", false)
		_, _, err := p.SetNetworkPolicySettings(ctx, NetworkPolicySetting{Mode: "open", EgressProxyMode: "sometimes"})
		var validation NetworkPolicyValidationError
		if !errors.As(err, &validation) || !strings.Contains(err.Error(), "egressProxyMode") {
			t.Fatalf("expected egressProxyMode validation error, got %v", err)
		}
	})
	t.Run("proxy mode requires installed deployment", func(t *testing.T) {
		p, _ := newTestProvisionerNP(t, "local", "open", "", false)
		_, _, err := p.SetNetworkPolicySettings(ctx, NetworkPolicySetting{Mode: "open", EgressProxyMode: "optional"})
		var notInstalled EgressProxyNotInstalledError
		if !errors.As(err, &notInstalled) || !strings.Contains(err.Error(), "proxy must be installed") {
			t.Fatalf("expected missing proxy validation error, got %v", err)
		}
	})
	t.Run("missing Cilium CRD", func(t *testing.T) {
		p, _ := newTestProvisionerNP(t, "local", "open", "", false)
		_, _, err := p.SetNetworkPolicySettings(ctx, NetworkPolicySetting{Mode: "restricted-cilium"})
		if err == nil || !strings.Contains(err.Error(), "CiliumNetworkPolicy CRD") {
			t.Fatalf("error = %v", err)
		}
	})
	t.Run("API rejects peer with field attribution", func(t *testing.T) {
		p, client := newTestProvisionerNP(t, "local", "open", "", false)
		client.PrependReactor("create", "networkpolicies", func(action k8stesting.Action) (bool, runtime.Object, error) {
			create := action.(k8stesting.CreateAction)
			if create.GetObject().(*networkingv1.NetworkPolicy).Name == "agenthive-peer-validation" {
				return true, nil, fmt.Errorf("peer invalid")
			}
			return false, nil, nil
		})
		_, _, err := p.SetNetworkPolicySettings(ctx, NetworkPolicySetting{Mode: "restricted", IngressFrom: []NetworkPolicyPeer{{IPBlock: &networkingv1.IPBlock{CIDR: "broken"}}}})
		if err == nil || !strings.Contains(err.Error(), "ingressFrom[0]") {
			t.Fatalf("error lacks ingressFrom[0]: %v", err)
		}
	})
}

func TestNetworkPolicySettingDefaultsEgressProxyModeOff(t *testing.T) {
	p, _ := newTestProvisionerNP(t, "local", "open", "", false)
	got, _, err := p.NetworkPolicySettings(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got.EgressProxyMode != "off" {
		t.Fatalf("egressProxyMode = %q, want off", got.EgressProxyMode)
	}
}

func TestNetworkPolicySettingChecksProxyDeploymentOnlyWhenEnablingOrChangingMode(t *testing.T) {
	ctx := context.Background()
	p, kube := newTestProvisionerNP(t, "local", "open", "", false)
	setting := NetworkPolicySetting{Mode: "open", AgentEgress: "open", EgressProxyMode: "optional"}
	if err := p.agentSettings.SetNetworkPolicySetting(ctx, setting); err != nil {
		t.Fatal(err)
	}
	p.networkPolicySetting.Store(&setting)
	p.networkPolicyInitialized.Store(true)
	if err := p.ValidateNetworkPolicySetting(ctx, NetworkPolicySetting{Mode: "restricted", AgentEgress: "open", EgressProxyMode: "optional"}); err != nil {
		t.Fatalf("same mode should remain editable after proxy removal: %v", err)
	}
	for _, action := range kube.Actions() {
		if action.GetResource().Resource == "deployments" {
			t.Fatalf("checked proxy deployment without changing the mode: %#v", action)
		}
	}
	err := p.ValidateNetworkPolicySetting(ctx, NetworkPolicySetting{Mode: "open", AgentEgress: "open", EgressProxyMode: "default"})
	var notInstalled EgressProxyNotInstalledError
	if !errors.As(err, &notInstalled) || !strings.Contains(err.Error(), "proxy must be installed") {
		t.Fatalf("transition to another proxy mode without deployment = %v", err)
	}
}

func TestNetworkPolicySettingDefaultPresetFailureDoesNotSaveSetting(t *testing.T) {
	ctx := context.Background()
	p, _ := newTestProvisionerNP(t, "local", "open", "", false)
	if err := p.store.Reserve(ctx, StoredSpec{Name: "default-agent", ID: "defaultagent123", Namespace: "hive-defaultagent123", AgentType: AgentOpenCode}, "request"); err != nil {
		t.Fatal(err)
	}
	scheme := runtime.NewScheme()
	if err := v1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	p.SetDefinitionClient(failingPresetListClient{Client: fakeclient.NewClientBuilder().WithScheme(scheme).Build(), err: fmt.Errorf("preset list unavailable")}, "agenthive")
	_, _, err := p.SetNetworkPolicySettings(ctx, NetworkPolicySetting{Mode: "open", AgentEgress: "restricted"})
	if err == nil || !strings.Contains(err.Error(), "preset list unavailable") {
		t.Fatalf("setting error = %v, want preset-list failure", err)
	}
	saved, _, err := p.NetworkPolicySettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if saved.AgentEgress != "open" {
		t.Fatalf("failed settings update persisted agentEgress=%q", saved.AgentEgress)
	}
}

func TestAppliedProxyWithoutDeploymentReportsDirectEgressBlocked(t *testing.T) {
	ctx := context.Background()
	p, _ := newTestProvisionerNP(t, "local", "open", "", false)
	spec := StoredSpec{Name: "proxy-down", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp", EgressProxyApplied: true}
	if err := p.store.Reserve(ctx, spec, "request"); err != nil {
		t.Fatal(err)
	}
	p.updateEgressProxyAvailability(ctx, spec)
	cr, err := p.store.GetCR(ctx, spec.ID)
	if err != nil {
		t.Fatal(err)
	}
	condition := apiMeta.FindStatusCondition(cr.Status.Conditions, "EgressProxyAvailable")
	if condition == nil || condition.Status != metav1.ConditionFalse || condition.Reason != "ProxyNotInstalled" || !strings.Contains(condition.Message, "direct egress remains blocked") {
		t.Fatalf("proxy availability condition = %#v", condition)
	}
}

func TestCapabilityFleetPeerPolicyTracksLivePeersAndDeletesWhenEmpty(t *testing.T) {
	p, client := newTestProvisionerNP(t, "local", "restricted", "", false)
	ctx := context.Background()
	policy := &networkingv1.NetworkPolicy{ObjectMeta: metav1.ObjectMeta{Name: "allow-ui-from-fleet-peers", Namespace: "hive-x-ui", Labels: map[string]string{managedByLabel: managedByValue}}, Spec: networkingv1.NetworkPolicySpec{Ingress: []networkingv1.NetworkPolicyIngressRule{{}}}}
	if _, err := client.NetworkingV1().NetworkPolicies(policy.Namespace).Create(ctx, policy, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	p.networkPolicySetting.Store(&NetworkPolicySetting{Mode: "restricted", IngressFrom: []NetworkPolicyPeer{{IPBlock: &networkingv1.IPBlock{CIDR: "192.0.2.0/24"}}}})
	if err := p.reconcileCapabilityFleetPeers(ctx, policy.Namespace); err != nil {
		t.Fatal(err)
	}
	updated, err := client.NetworkingV1().NetworkPolicies(policy.Namespace).Get(ctx, policy.Name, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(updated.Spec.Ingress) != 1 || updated.Spec.Ingress[0].From[0].IPBlock.CIDR != "192.0.2.0/24" {
		t.Fatalf("live peers not applied: %+v", updated.Spec.Ingress)
	}
	p.networkPolicySetting.Store(&NetworkPolicySetting{Mode: "restricted"})
	if err := p.reconcileCapabilityFleetPeers(ctx, policy.Namespace); err != nil {
		t.Fatal(err)
	}
	if _, err := client.NetworkingV1().NetworkPolicies(policy.Namespace).Get(ctx, policy.Name, metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatalf("empty peer policy still exists: %v", err)
	}
}

func TestEnsureCapabilityFleetPeersPolicyDeletesWhenEmpty(t *testing.T) {
	p, client := newTestProvisionerNP(t, "local", "restricted", "", false)
	ctx := context.Background()
	cap := sandboxCapability()
	capNS := "hive-x-sandbox"
	policy := &networkingv1.NetworkPolicy{ObjectMeta: metav1.ObjectMeta{
		Name: "allow-sandbox-from-fleet-peers", Namespace: capNS,
		Labels: map[string]string{managedByLabel: managedByValue},
	}}
	if _, err := client.NetworkingV1().NetworkPolicies(capNS).Create(ctx, policy, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := p.ensureCapabilityFleetPeersPolicy(ctx, capNS, cap); err != nil {
		t.Fatal(err)
	}
	if _, err := client.NetworkingV1().NetworkPolicies(capNS).Get(ctx, policy.Name, metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatalf("empty peer policy still exists: %v", err)
	}
}

func TestNetworkPolicySaveReconcilesExistingSandboxFleetPeers(t *testing.T) {
	p, client := newTestProvisionerNP(t, "local", "restricted", "", false)
	client.PrependReactor("create", "networkpolicies", func(action k8stesting.Action) (bool, runtime.Object, error) {
		if action.(k8stesting.CreateAction).GetObject().(*networkingv1.NetworkPolicy).Name == "agenthive-peer-validation" {
			return true, nil, nil
		}
		return false, nil, nil
	})
	ctx := context.Background()
	spec := StoredSpec{Name: "peer-test", ID: "peer-test-id", Namespace: "hive-peer-test", AgentType: AgentOpenCode}
	if err := p.store.Reserve(ctx, spec, "req"); err != nil {
		t.Fatal(err)
	}
	if _, err := client.CoreV1().Namespaces().Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: spec.Namespace + "-sandbox", Labels: map[string]string{instanceIDLabel: spec.ID}}}, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	name := "allow-sandbox-from-fleet-peers"
	assertPeer := func(want string) {
		t.Helper()
		policy, err := client.NetworkingV1().NetworkPolicies(spec.Namespace+"-sandbox").Get(ctx, name, metav1.GetOptions{})
		if want == "" {
			if !apierrors.IsNotFound(err) {
				t.Fatalf("policy should be deleted, got %v", err)
			}
			return
		}
		if err != nil {
			t.Fatalf("get policy: %v", err)
		}
		if got := policy.Spec.Ingress[0].From[0].IPBlock.CIDR; got != want {
			t.Fatalf("peer = %q, want %q", got, want)
		}
	}
	for _, cidr := range []string{"192.0.2.0/24", "198.51.100.0/24", ""} {
		setting := NetworkPolicySetting{Mode: "restricted"}
		if cidr != "" {
			setting.IngressFrom = []NetworkPolicyPeer{{IPBlock: &networkingv1.IPBlock{CIDR: cidr}}}
		}
		if _, _, err := p.SetNetworkPolicySettings(ctx, setting); err != nil {
			t.Fatalf("save peers %q: %v", cidr, err)
		}
		assertPeer(cidr)
	}
}

func TestStartupReconcileCorrectsStaleSandboxFleetPeersAndKeepsUnmanagedPolicy(t *testing.T) {
	p, client := newTestProvisionerNP(t, "local", "restricted", "", false)
	ctx := context.Background()
	spec := StoredSpec{Name: "stale-test", ID: "stale-test-id", Namespace: "hive-stale-test", AgentType: AgentOpenCode}
	if err := p.store.Reserve(ctx, spec, "req"); err != nil {
		t.Fatal(err)
	}
	sandboxNS := spec.Namespace + "-sandbox"
	if _, err := client.CoreV1().Namespaces().Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: sandboxNS, Labels: map[string]string{instanceIDLabel: spec.ID}}}, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	managed := &networkingv1.NetworkPolicy{ObjectMeta: metav1.ObjectMeta{Name: "allow-sandbox-from-fleet-peers", Namespace: sandboxNS, Labels: map[string]string{managedByLabel: managedByValue}}, Spec: networkingv1.NetworkPolicySpec{Ingress: []networkingv1.NetworkPolicyIngressRule{{From: []networkingv1.NetworkPolicyPeer{{IPBlock: &networkingv1.IPBlock{CIDR: "192.0.2.0/24"}}}}}}}
	if _, err := client.NetworkingV1().NetworkPolicies(sandboxNS).Create(ctx, managed, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	p.networkPolicySetting.Store(&NetworkPolicySetting{Mode: "restricted", IngressFrom: []NetworkPolicyPeer{{IPBlock: &networkingv1.IPBlock{CIDR: "198.51.100.0/24"}}}})
	p.ReconcileNetworkPolicies(ctx)
	got, err := client.NetworkingV1().NetworkPolicies(sandboxNS).Get(ctx, managed.Name, metav1.GetOptions{})
	if err != nil || got.Spec.Ingress[0].From[0].IPBlock.CIDR != "198.51.100.0/24" {
		t.Fatalf("startup did not correct stale managed policy: policy=%v err=%v", got, err)
	}
	if err := client.NetworkingV1().NetworkPolicies(sandboxNS).Delete(ctx, managed.Name, metav1.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	unmanaged := managed.DeepCopy()
	unmanaged.Labels = nil
	unmanaged.Spec.Ingress[0].From[0].IPBlock.CIDR = "203.0.113.0/24"
	if _, err := client.NetworkingV1().NetworkPolicies(sandboxNS).Create(ctx, unmanaged, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	p.ReconcileNetworkPolicies(ctx)
	got, err = client.NetworkingV1().NetworkPolicies(sandboxNS).Get(ctx, unmanaged.Name, metav1.GetOptions{})
	if err != nil || got.Spec.Ingress[0].From[0].IPBlock.CIDR != "203.0.113.0/24" {
		t.Fatalf("startup changed unmanaged policy: policy=%v err=%v", got, err)
	}
}

func TestReconcileCapabilityFleetPeersSupportsExtensionAndMissingSandbox(t *testing.T) {
	p, client := newTestProvisionerNP(t, "local", "restricted", "", false)
	ctx := context.Background()
	spec := StoredSpec{Name: "no-sandbox", ID: "no-sandbox-id", Namespace: "hive-no-sandbox", AgentType: AgentOpenCode}
	if err := p.store.Reserve(ctx, spec, "req"); err != nil {
		t.Fatal(err)
	}
	if count, failures, err := p.reconcileNetworkPolicies(ctx); err != nil || count != 1 || len(failures) != 0 {
		t.Fatalf("agent without sandbox reconcile: count=%d failures=%v err=%v", count, failures, err)
	}

	scheme := runtime.NewScheme()
	if err := v1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	cap := &v1alpha1.AgentCapability{
		ObjectMeta: metav1.ObjectMeta{Name: "custom-web", Namespace: "agenthive"},
		Spec:       v1alpha1.AgentCapabilitySpec{ShortName: "custom-web", Namespace: &v1alpha1.CapabilityNamespaceSpec{IngressFromFleetPeers: true}},
	}
	p.extensionRenderer = NewExtensionRenderer(fakeclient.NewClientBuilder().WithScheme(scheme).WithObjects(cap).Build(), "agenthive")
	capNS := "hive-no-sandbox-custom-web"
	if _, err := client.CoreV1().Namespaces().Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: capNS, Labels: map[string]string{instanceIDLabel: spec.ID, "agenthive.io/capability": cap.Name}}}, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	ns, err := client.CoreV1().Namespaces().Get(ctx, capNS, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	p.networkPolicySetting.Store(&NetworkPolicySetting{Mode: "restricted", IngressFrom: []NetworkPolicyPeer{{IPBlock: &networkingv1.IPBlock{CIDR: "192.0.2.0/24"}}}})
	if err := p.reconcileCapabilityNamespaceFleetPeers(ctx, spec.Namespace, *ns); err != nil {
		t.Fatal(err)
	}
	if _, err := client.NetworkingV1().NetworkPolicies(capNS).Get(ctx, "allow-custom-web-from-fleet-peers", metav1.GetOptions{}); err != nil {
		t.Fatalf("extension fleet peer policy was not created: %v", err)
	}
}

func TestNetworkPolicyOpen(t *testing.T) {
	p, client := newTestProvisionerNP(t, "none", "open", "", false)
	ctx := context.Background()

	if err := p.ensureNetworkPolicies(ctx, "hive-test", "opencode-01"); err != nil {
		t.Fatal(err)
	}

	// default-deny-ingress
	np, err := client.NetworkingV1().NetworkPolicies("hive-test").Get(ctx, "default-deny-ingress", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if np.Labels[managedByLabel] != managedByValue {
		t.Errorf("managed-by label = %q, want %q", np.Labels[managedByLabel], managedByValue)
	}
	if len(np.Spec.PolicyTypes) != 1 || np.Spec.PolicyTypes[0] != networkingv1.PolicyTypeIngress {
		t.Errorf("policyTypes = %v", np.Spec.PolicyTypes)
	}

	// allow-exposed-ports: no From restrictions
	allow, err := client.NetworkingV1().NetworkPolicies("hive-test").Get(ctx, "allow-exposed-ports", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(allow.Spec.Ingress) != 1 {
		t.Fatalf("ingress rules = %d, want 1", len(allow.Spec.Ingress))
	}
	if len(allow.Spec.Ingress[0].From) != 0 {
		t.Errorf("from rules = %d, want 0 (unrestricted)", len(allow.Spec.Ingress[0].From))
	}
	ports := portNumbers(allow.Spec.Ingress[0].Ports)
	if !portsEqual(ports, []int32{4096, 7681, 8080, 8081, 5800}) {
		t.Errorf("ports = %v, want [4096 7681 8080 8081 5800]", ports)
	}

	// buildkitd NetworkPolicy is now a chart template (buildkitd-networkpolicy.yaml),
	// not created by Go code -- verified in buildkit_chart_test.go

	// registry network policies are now created by the capability namespace
	// path (access.from), not by ensureNetworkPoliciesOpen -- verified in
	// capabilitynamespace_test.go
}

// assertBuildkitdPeer checks a peer admits exactly the instance's buildkitd
// pod in its build namespace (#301).
func assertBuildkitdPeer(t *testing.T, peer networkingv1.NetworkPolicyPeer, namespace string) {
	t.Helper()
	if peer.NamespaceSelector == nil || peer.NamespaceSelector.MatchLabels["kubernetes.io/metadata.name"] != namespace+"-build" {
		t.Errorf("buildkitd peer namespaceSelector = %+v, want %s-build", peer.NamespaceSelector, namespace)
	}
	if peer.PodSelector == nil || peer.PodSelector.MatchLabels["app"] != namespace+"-buildkitd" {
		t.Errorf("buildkitd peer podSelector = %+v, want app=%s-buildkitd", peer.PodSelector, namespace)
	}
}

func TestNetworkPolicyRestricted(t *testing.T) {
	p, client := newTestProvisionerNP(t, "local", "restricted", "", false)
	p.cfg.IngressFrom = []NetworkPolicyPeer{
		{NamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"kubernetes.io/metadata.name": "cilium-system"}}},
	}
	p.networkPolicySetting.Store(&NetworkPolicySetting{Mode: "restricted", IngressFrom: p.cfg.IngressFrom})
	ctx := context.Background()

	if err := p.ensureNetworkPolicies(ctx, "hive-test", "opencode-01"); err != nil {
		t.Fatal(err)
	}

	// allow-exposed-ports: restricted
	allow, err := client.NetworkingV1().NetworkPolicies("hive-test").Get(ctx, "allow-exposed-ports", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}

	// Should have 4 rules: AgentHive ns, same ns, sandbox ns, ingressFrom peer
	if len(allow.Spec.Ingress) != 4 {
		t.Fatalf("ingress rules = %d, want 4", len(allow.Spec.Ingress))
	}

	// Rule 0: AgentHive namespace
	rule0 := allow.Spec.Ingress[0]
	if len(rule0.From) != 1 || rule0.From[0].NamespaceSelector == nil {
		t.Fatal("rule 0 should have namespaceSelector for AgentHive ns")
	}
	if rule0.From[0].NamespaceSelector.MatchLabels["kubernetes.io/metadata.name"] != "agenthive" {
		t.Errorf("rule 0 ns = %q, want agenthive", rule0.From[0].NamespaceSelector.MatchLabels["kubernetes.io/metadata.name"])
	}

	// Rule 1: same namespace
	rule1 := allow.Spec.Ingress[1]
	if len(rule1.From) != 1 || rule1.From[0].PodSelector == nil {
		t.Fatal("rule 1 should have podSelector for same ns")
	}

	// Rule 2: sandbox namespace
	rule2 := allow.Spec.Ingress[2]
	if len(rule2.From) != 1 || rule2.From[0].NamespaceSelector == nil {
		t.Fatal("rule 2 should have namespaceSelector for sandbox ns")
	}
	if rule2.From[0].NamespaceSelector.MatchLabels["kubernetes.io/metadata.name"] != "hive-test-sandbox" {
		t.Errorf("rule 2 ns = %q, want hive-test-sandbox", rule2.From[0].NamespaceSelector.MatchLabels["kubernetes.io/metadata.name"])
	}

	// Rule 3: ingressFrom peer
	rule3 := allow.Spec.Ingress[3]
	if len(rule3.From) != 1 || rule3.From[0].NamespaceSelector == nil {
		t.Fatal("rule 3 should have namespaceSelector for ingressFrom peer")
	}
	if rule3.From[0].NamespaceSelector.MatchLabels["kubernetes.io/metadata.name"] != "cilium-system" {
		t.Errorf("rule 3 ns = %q, want cilium-system", rule3.From[0].NamespaceSelector.MatchLabels["kubernetes.io/metadata.name"])
	}

	// buildkitd NetworkPolicy is now a chart template (buildkitd-networkpolicy.yaml),
	// not created by Go code -- verified in buildkit_chart_test.go

	// registry network policies are now created by the capability namespace
	// path (access.from), not by ensureNetworkPoliciesRestricted -- verified
	// in capabilitynamespace_test.go
}

func TestNetworkPolicyRestrictedNoCiliumCRD(t *testing.T) {
	p, client := newTestProvisionerNP(t, "local", "restricted", "", false)
	ctx := context.Background()

	if err := p.ensureNetworkPolicies(ctx, "hive-test", "opencode-01"); err != nil {
		t.Fatal(err)
	}

	// Standard policies should exist.
	np, err := client.NetworkingV1().NetworkPolicies("hive-test").Get(ctx, "allow-exposed-ports", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(np.Spec.Ingress) < 3 {
		t.Fatalf("ingress rules = %d, want at least 3", len(np.Spec.Ingress))
	}
}

func TestNetworkPolicyRestrictedCiliumAuto(t *testing.T) {
	// With Cilium CRD and auto, ensureCiliumGatewayPolicy should attempt
	// to create the CiliumNetworkPolicy and succeed (no error).
	client := fake.NewSimpleClientset()
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(),
		map[schema.GroupVersionResource]string{
			ciliumNetworkPolicyGVR: "CiliumNetworkPolicyList",
		})

	store := NewStore(client, dyn, "agenthive")
	settings := NewAgentSettingsStore(client, "agenthive")
	settings.SetDefaultToolsImage("example.com/agent-tools", "v1")
	settings.SetDefaultRuntimeImage("example.com/agent-runtime", "v1")

	cfg := DefaultConfig()
	cfg.AuthMode = "local"
	cfg.NetworkPolicyMode = "restricted"
	cfg.AgentHiveNamespace = "agenthive"

	p := &Provisioner{
		k8s:           client,
		dyn:           dyn,
		store:         store,
		agentSettings: settings,
		cfg:           cfg,
	}
	p.ciliumCRDExists.Store(true)
	p.networkPolicySetting.Store(&NetworkPolicySetting{Mode: "restricted-cilium"})

	ctx := context.Background()
	ports := []networkingv1.NetworkPolicyPort{
		{Port: ptrIntOrString(intstr.FromInt32(4096))},
		{Port: ptrIntOrString(intstr.FromInt32(7681))},
		{Port: ptrIntOrString(intstr.FromInt32(8080))},
		{Port: ptrIntOrString(intstr.FromInt32(8081))},
		{Port: ptrIntOrString(intstr.FromInt32(5800))},
	}

	// Should not error when CRD exists and dyn client is available.
	if err := p.ensureCiliumGatewayPolicy(ctx, "hive-test", ports); err != nil {
		t.Fatalf("ensureCiliumGatewayPolicy: %v", err)
	}

	// Verify the CiliumNetworkPolicy was created in the fake dynamic client.
	gvr := schema.GroupVersionResource{Group: "cilium.io", Version: "v2", Resource: "ciliumnetworkpolicies"}
	obj, err := dyn.Resource(gvr).Namespace("hive-test").Get(ctx, "allow-gateway-ingress", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("CiliumNetworkPolicy not created: %v", err)
	}
	if obj.GetLabels()[managedByLabel] != managedByValue {
		t.Errorf("managed-by = %q, want %q", obj.GetLabels()[managedByLabel], managedByValue)
	}
}

func TestNetworkPolicyRestrictedCiliumFalse(t *testing.T) {
	// With Cilium CRD but ciliumGatewayIngress=false, CiliumNetworkPolicy should NOT be created.
	client := fake.NewSimpleClientset()

	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(),
		map[schema.GroupVersionResource]string{
			agentInstanceGVR:       "AgentInstanceList",
			ciliumNetworkPolicyGVR: "CiliumNetworkPolicyList",
		})

	store := NewStore(client, dyn, "agenthive")
	settings := NewAgentSettingsStore(client, "agenthive")
	settings.SetDefaultToolsImage("example.com/agent-tools", "v1")
	settings.SetDefaultRuntimeImage("example.com/agent-runtime", "v1")

	cfg := DefaultConfig()
	cfg.AuthMode = "local"
	cfg.NetworkPolicyMode = "restricted"
	cfg.AgentHiveNamespace = "agenthive"

	p := &Provisioner{
		k8s:           client,
		dyn:           dyn,
		store:         store,
		agentSettings: settings,
		cfg:           cfg,
	}
	p.ciliumCRDExists.Store(true)

	ctx := context.Background()
	if err := p.ensureNetworkPolicies(ctx, "hive-test", "opencode-01"); err != nil {
		t.Fatal(err)
	}

	// CiliumNetworkPolicy should NOT exist. The fake dynamic client
	// doesn't return NotFound for missing objects, so we List instead.
	gvr := schema.GroupVersionResource{Group: "cilium.io", Version: "v2", Resource: "ciliumnetworkpolicies"}
	objs, err := dyn.Resource(gvr).Namespace("hive-test").List(ctx, metav1.ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for _, obj := range objs.Items {
		if obj.GetName() == "allow-gateway-ingress" {
			t.Error("expected CiliumNetworkPolicy not to exist")
		}
	}
}

func TestSandboxNetworkPolicies(t *testing.T) {
	p, client := newTestProvisionerNP(t, "local", "restricted", "", false)
	ctx := context.Background()

	// The sandbox network policies are now created via the generic
	// capability namespace path (ensureCapabilityAccessPolicies).
	// Test that the same-namespace policy is created.
	cap := sandboxCapability()
	if err := p.ensureCapabilityAccessPolicies(ctx, "hive-test", cap, "hive-test-sandbox"); err != nil {
		t.Fatal(err)
	}

	// default-deny-ingress is created by ensureCapabilityNamespace, not here.
	// The same-namespace policy should exist.
	allow, err := client.NetworkingV1().NetworkPolicies("hive-test-sandbox").Get(ctx, "allow-same-namespace", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if allow.Labels[managedByLabel] != managedByValue {
		t.Errorf("managed-by = %q, want %q", allow.Labels[managedByLabel], managedByValue)
	}

	// allow-sandbox-from-agent should also exist (from the access entry).
	allow2, err := client.NetworkingV1().NetworkPolicies("hive-test-sandbox").Get(ctx, "allow-sandbox-from-agent", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(allow2.Spec.Ingress) < 1 {
		t.Fatalf("sandbox ingress rules = %d, want at least 1", len(allow2.Spec.Ingress))
	}
}

func TestModeSwitchOpenRemovesSandboxPolicies(t *testing.T) {
	// Create sandbox policies via the generic capability path.
	p, client := newTestProvisionerNP(t, "local", "restricted", "", false)
	ctx := context.Background()

	cap := sandboxCapability()
	if err := p.ensureCapabilityAccessPolicies(ctx, "hive-test", cap, "hive-test-sandbox"); err != nil {
		t.Fatal(err)
	}

	// Verify they exist.
	_, err := client.NetworkingV1().NetworkPolicies("hive-test-sandbox").Get(ctx, "allow-same-namespace", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}

	// Cleanup via generic path.
	p.cleanupCapabilityAccessPolicies(ctx, "hive-test-sandbox", cap)

	// Should be gone.
	_, err = client.NetworkingV1().NetworkPolicies("hive-test-sandbox").Get(ctx, "allow-same-namespace", metav1.GetOptions{})
	if !apierrors.IsNotFound(err) {
		t.Errorf("expected allow-same-namespace to be deleted, got %v", err)
	}
}

func TestModeSwitchRemovesCiliumOnly(t *testing.T) {
	// Create CiliumNetworkPolicy in restricted mode, then verify
	// deleteCiliumGatewayPolicy removes it directly.
	p, client := newTestProvisionerNP(t, "local", "restricted-cilium", "", true)
	ctx := context.Background()

	if err := p.ensureNetworkPolicies(ctx, "hive-test", "opencode-01"); err != nil {
		t.Fatal(err)
	}

	// Verify CiliumNetworkPolicy exists.
	gvr := schema.GroupVersionResource{Group: "cilium.io", Version: "v2", Resource: "ciliumnetworkpolicies"}
	objs, err := p.dyn.Resource(gvr).Namespace("hive-test").List(ctx, metav1.ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(objs.Items) == 0 {
		t.Fatal("CiliumNetworkPolicy not created")
	}

	// Delete directly.
	if err := p.deleteCiliumGatewayPolicy(ctx, "hive-test"); err != nil {
		t.Fatalf("deleteCiliumGatewayPolicy: %v", err)
	}

	// Should be gone.
	objs, err = p.dyn.Resource(gvr).Namespace("hive-test").List(ctx, metav1.ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for _, obj := range objs.Items {
		if obj.GetName() == "allow-gateway-ingress" {
			t.Error("expected CiliumNetworkPolicy to be deleted")
		}
	}
	_ = client
}

func TestForeignPolicyNotTouched(t *testing.T) {
	p, client := newTestProvisionerNP(t, "local", "restricted", "", false)
	ctx := context.Background()

	// Create a foreign NetworkPolicy (no managed-by label).
	_, err := client.NetworkingV1().NetworkPolicies("hive-test").Create(ctx, &networkingv1.NetworkPolicy{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "user-policy",
			Namespace: "hive-test",
			Labels:    map[string]string{"app": "user-app"},
		},
		Spec: networkingv1.NetworkPolicySpec{
			PodSelector: metav1.LabelSelector{},
			PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeIngress},
		},
	}, metav1.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}

	// Apply restricted policies.
	if err := p.ensureNetworkPolicies(ctx, "hive-test", "opencode-01"); err != nil {
		t.Fatal(err)
	}

	// Foreign policy should still exist.
	np, err := client.NetworkingV1().NetworkPolicies("hive-test").Get(ctx, "user-policy", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("foreign policy deleted: %v", err)
	}
	if np.Labels["app"] != "user-app" {
		t.Errorf("foreign policy modified: labels = %v", np.Labels)
	}

	// Switch to open mode.
	p.cfg.AuthMode = "none"
	p.cfg.NetworkPolicyMode = "open"
	p.networkPolicySetting.Store(&NetworkPolicySetting{Mode: "open"})

	// Re-apply open policies.
	if err := p.ensureNetworkPolicies(ctx, "hive-test", "opencode-01"); err != nil {
		t.Fatal(err)
	}

	// Foreign policy should still exist.
	np, err = client.NetworkingV1().NetworkPolicies("hive-test").Get(ctx, "user-policy", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("foreign policy deleted on mode switch: %v", err)
	}
}

func TestIdempotent(t *testing.T) {
	p, client := newTestProvisionerNP(t, "local", "restricted", "", false)
	ctx := context.Background()

	// Apply twice.
	if err := p.ensureNetworkPolicies(ctx, "hive-test", "opencode-01"); err != nil {
		t.Fatal(err)
	}
	if err := p.ensureNetworkPolicies(ctx, "hive-test", "opencode-01"); err != nil {
		t.Fatal(err)
	}

	// Policies should exist and be correct.
	np, err := client.NetworkingV1().NetworkPolicies("hive-test").Get(ctx, "allow-exposed-ports", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(np.Spec.Ingress) != 3 {
		t.Errorf("ingress rules = %d, want 3 (no ingressFrom peers)", len(np.Spec.Ingress))
	}
}

func TestIngressFromWithPodSelectorAndIPBlock(t *testing.T) {
	client := fake.NewSimpleClientset()
	store := NewStore(client, newFakeDynamic(), "agenthive")
	settings := NewAgentSettingsStore(client, "agenthive")
	settings.SetDefaultToolsImage("example.com/agent-tools", "v1")
	settings.SetDefaultRuntimeImage("example.com/agent-runtime", "v1")

	cfg := DefaultConfig()
	cfg.AuthMode = "local"
	cfg.NetworkPolicyMode = "restricted"
	cfg.AgentHiveNamespace = "agenthive"
	cfg.IngressFrom = []NetworkPolicyPeer{
		{PodSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": "ingress"}}},
		{IPBlock: &networkingv1.IPBlock{CIDR: "10.0.0.0/8"}},
	}

	p := &Provisioner{
		k8s:           client,
		store:         store,
		agentSettings: settings,
		cfg:           cfg,
	}
	p.networkPolicySetting.Store(&NetworkPolicySetting{Mode: "restricted", IngressFrom: append([]NetworkPolicyPeer(nil), cfg.IngressFrom...)})

	ctx := context.Background()
	if err := p.ensureNetworkPolicies(ctx, "hive-test", "opencode-01"); err != nil {
		t.Fatal(err)
	}

	allow, err := client.NetworkingV1().NetworkPolicies("hive-test").Get(ctx, "allow-exposed-ports", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}

	// 3 base rules + 2 ingressFrom = 5
	if len(allow.Spec.Ingress) != 5 {
		t.Fatalf("ingress rules = %d, want 5", len(allow.Spec.Ingress))
	}

	// Rule 3: podSelector
	rule3 := allow.Spec.Ingress[3]
	if rule3.From[0].PodSelector == nil {
		t.Fatal("rule 3 should have podSelector")
	}
	if rule3.From[0].PodSelector.MatchLabels["app"] != "ingress" {
		t.Errorf("rule 3 podSelector = %v, want app=ingress", rule3.From[0].PodSelector.MatchLabels)
	}

	// Rule 4: ipBlock
	rule4 := allow.Spec.Ingress[4]
	if rule4.From[0].IPBlock == nil {
		t.Fatal("rule 4 should have ipBlock")
	}
	if rule4.From[0].IPBlock.CIDR != "10.0.0.0/8" {
		t.Errorf("rule 4 ipBlock = %v, want 10.0.0.0/8", rule4.From[0].IPBlock.CIDR)
	}
}

func TestDeleteAgentHivePolicySkipsForeign(t *testing.T) {
	client := fake.NewSimpleClientset()
	store := NewStore(client, newFakeDynamic(), "agenthive")
	p := &Provisioner{
		k8s:   client,
		store: store,
		cfg:   DefaultConfig(),
	}

	ctx := context.Background()

	// Create a foreign policy with the same name.
	_, err := client.NetworkingV1().NetworkPolicies("hive-test").Create(ctx, &networkingv1.NetworkPolicy{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "default-deny-ingress",
			Namespace: "hive-test",
			Labels:    map[string]string{"app": "user-app"},
		},
		Spec: networkingv1.NetworkPolicySpec{
			PodSelector: metav1.LabelSelector{},
			PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeIngress},
		},
	}, metav1.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}

	// deleteAgentHivePolicy should skip it (no managed-by label).
	if err := p.deleteAgentHivePolicy(ctx, "hive-test", "default-deny-ingress"); err != nil {
		t.Fatal(err)
	}

	// Should still exist.
	_, err = client.NetworkingV1().NetworkPolicies("hive-test").Get(ctx, "default-deny-ingress", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("foreign policy deleted: %v", err)
	}
}

func TestReconcileSkipsFailingInstance(t *testing.T) {
	// Create two instances in the store.
	client := fake.NewSimpleClientset()
	store := NewStore(client, newFakeDynamic(), "agenthive")
	settings := NewAgentSettingsStore(client, "agenthive")
	settings.SetDefaultToolsImage("example.com/agent-tools", "v1")
	settings.SetDefaultRuntimeImage("example.com/agent-runtime", "v1")

	cfg := DefaultConfig()
	cfg.AuthMode = "local"
	cfg.NetworkPolicyMode = "restricted"
	cfg.AgentHiveNamespace = "agenthive"

	p := &Provisioner{
		k8s:           client,
		store:         store,
		agentSettings: settings,
		cfg:           cfg,
	}

	ctx := context.Background()

	// Create instance 1 namespace.
	if _, err := client.CoreV1().Namespaces().Create(ctx, &corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{
			Name: "hive-a1",
			Labels: map[string]string{
				managedByLabel:    managedByValue,
				instanceIDLabel:   "a1",
				instanceNameLabel: "inst-a1",
			},
		},
	}, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}

	// Create instance 2 namespace.
	if _, err := client.CoreV1().Namespaces().Create(ctx, &corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{
			Name: "hive-a2",
			Labels: map[string]string{
				managedByLabel:    managedByValue,
				instanceIDLabel:   "a2",
				instanceNameLabel: "inst-a2",
			},
		},
	}, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}

	// Reconcile (no instances in store yet, so nothing to do — but it shouldn't crash).
	p.ReconcileNetworkPolicies(ctx)

	// Verify instance namespaces exist.
	_, err := client.CoreV1().Namespaces().Get(ctx, "hive-a1", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("instance 1 namespace missing: %v", err)
	}
}

func TestNetworkPolicyPeerToPeer(t *testing.T) {
	peer := NetworkPolicyPeer{
		NamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"kubernetes.io/metadata.name": "test"}},
		PodSelector:       &metav1.LabelSelector{MatchLabels: map[string]string{"app": "test"}},
		IPBlock:           &networkingv1.IPBlock{CIDR: "10.0.0.0/8"},
	}
	p := peer.toPeer()
	if p.NamespaceSelector == nil || p.PodSelector == nil || p.IPBlock == nil {
		t.Fatal("all fields should be set")
	}
}

// ---- Helpers ----

func portNumbers(ports []networkingv1.NetworkPolicyPort) []int32 {
	out := make([]int32, 0, len(ports))
	for _, p := range ports {
		out = append(out, int32(p.Port.IntValue()))
	}
	return out
}

func portsEqual(a, b []int32) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// Suppress unused import warning.
var _ = fmt.Sprintf

// cnpFor returns the allow-gateway-ingress CiliumNetworkPolicy in ns, or nil.
func cnpFor(t *testing.T, p *Provisioner, ns string) *unstructured.Unstructured {
	t.Helper()
	obj, err := p.dyn.Resource(ciliumNetworkPolicyGVR).Namespace(ns).Get(context.Background(), "allow-gateway-ingress", metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	return obj
}

func foreignCNP(ns string) *unstructured.Unstructured {
	return &unstructured.Unstructured{Object: map[string]interface{}{
		"apiVersion": "cilium.io/v2",
		"kind":       "CiliumNetworkPolicy",
		"metadata":   map[string]interface{}{"name": "allow-gateway-ingress", "namespace": ns},
		"spec":       map[string]interface{}{"endpointSelector": map[string]interface{}{}, "description": "admin-owned"},
	}}
}

func TestCiliumPolicyReappliedAndForeignLeftAlone(t *testing.T) {
	p, _ := newTestProvisionerNP(t, "local", "restricted-cilium", "", true)
	ctx := context.Background()

	// Applying twice updates AgentHive's own object in place.
	for i := 0; i < 2; i++ {
		if err := p.ensureNetworkPolicies(ctx, "hive-a", "opencode-01"); err != nil {
			t.Fatal(err)
		}
	}
	own := cnpFor(t, p, "hive-a")
	if own == nil || own.GetLabels()[managedByLabel] != managedByValue {
		t.Fatalf("own CiliumNetworkPolicy missing or unlabelled: %v", own)
	}
	rules, _, _ := unstructured.NestedSlice(own.Object, "spec", "ingress")
	if len(rules) != 1 {
		t.Fatalf("ingress rules = %d, want 1", len(rules))
	}
	toPorts, ok := rules[0].(map[string]interface{})["toPorts"].([]interface{})
	if !ok || len(toPorts) != 1 {
		t.Fatalf("instance namespace rule must be port-scoped, got %v", rules[0])
	}

	// A same-named policy without AgentHive's label is neither overwritten
	// nor deleted.
	if _, err := p.dyn.Resource(ciliumNetworkPolicyGVR).Namespace("hive-b").Create(ctx, foreignCNP("hive-b"), metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := p.ensureNetworkPolicies(ctx, "hive-b", "opencode-01"); err != nil {
		t.Fatal(err)
	}
	if got := cnpFor(t, p, "hive-b"); got == nil || got.GetLabels()[managedByLabel] == managedByValue {
		t.Fatalf("foreign CiliumNetworkPolicy was taken over: %v", got)
	}
	if err := p.deleteCiliumGatewayPolicy(ctx, "hive-b"); err != nil {
		t.Fatal(err)
	}
	if cnpFor(t, p, "hive-b") == nil {
		t.Fatal("foreign CiliumNetworkPolicy was deleted")
	}
	if err := p.deleteCiliumGatewayPolicy(ctx, "hive-a"); err != nil {
		t.Fatal(err)
	}
	if cnpFor(t, p, "hive-a") != nil {
		t.Fatal("AgentHive's own CiliumNetworkPolicy was not deleted")
	}
}

func TestSandboxCiliumPolicyNotPortScoped(t *testing.T) {
	p, _ := newTestProvisionerNP(t, "local", "restricted-cilium", "", true)
	// The sandbox Cilium policy is now created via ensureCiliumGatewayPolicy
	// which is called from ensureCapabilityAccessPolicies.
	if err := p.ensureCiliumGatewayPolicy(context.Background(), "hive-a-sandbox", nil); err != nil {
		t.Fatal(err)
	}
	cnp := cnpFor(t, p, "hive-a-sandbox")
	if cnp == nil {
		t.Fatal("sandbox CiliumNetworkPolicy not created")
	}
	rules, _, _ := unstructured.NestedSlice(cnp.Object, "spec", "ingress")
	if len(rules) != 1 {
		t.Fatalf("ingress rules = %d, want 1", len(rules))
	}
	rule := rules[0].(map[string]interface{})
	if _, has := rule["toPorts"]; has {
		t.Fatalf("sandbox rule must allow every port, got toPorts %v", rule["toPorts"])
	}
	if ents, _ := rule["fromEntities"].([]interface{}); len(ents) != 1 || ents[0] != "ingress" {
		t.Fatalf("fromEntities = %v, want [ingress]", rule["fromEntities"])
	}
}

func TestRestrictedModeDoesNotEnableCiliumPolicy(t *testing.T) {
	p, _ := newTestProvisionerNP(t, "local", "restricted", "", true)
	if err := p.ensureCiliumGatewayPolicy(context.Background(), "hive-a", nil); err != nil {
		t.Fatal(err)
	}
	if cnpFor(t, p, "hive-a") != nil {
		t.Fatal("restricted mode created a Cilium policy")
	}
}

func TestCiliumGatewayPolicySkipsMissingSandboxNamespace(t *testing.T) {
	p, client := newTestProvisionerNP(t, "local", "restricted-cilium", "", true)
	ctx := context.Background()

	if err := p.ensureCiliumGatewayPolicyIfNamespaceExists(ctx, "hive-a-sandbox", nil); err != nil {
		t.Fatalf("missing optional sandbox namespace: %v", err)
	}
	if cnpFor(t, p, "hive-a-sandbox") != nil {
		t.Fatal("created a Cilium policy in a missing sandbox namespace")
	}

	if _, err := client.CoreV1().Namespaces().Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "hive-a-sandbox"}}, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := p.ensureCiliumGatewayPolicyIfNamespaceExists(ctx, "hive-a-sandbox", nil); err != nil {
		t.Fatalf("existing sandbox namespace: %v", err)
	}
	if cnpFor(t, p, "hive-a-sandbox") == nil {
		t.Fatal("did not create Cilium policy in existing sandbox namespace")
	}
}

// TestStaleRegistryPolicyRemoved: ensureNetworkPolicies (open and restricted)
// deletes the stale allow-registry-from-same-namespace policy that was created
// by Go code before the registry moved to a capability namespace.
func TestStaleRegistryPolicyRemoved(t *testing.T) {
	ctx := context.Background()

	t.Run("open", func(t *testing.T) {
		p, client := newTestProvisionerNP(t, "none", "open", "", false)
		// Pre-create the stale policy.
		stale := &networkingv1.NetworkPolicy{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "allow-registry-from-same-namespace",
				Namespace: "hive-test",
				Labels:    map[string]string{managedByLabel: managedByValue},
			},
		}
		if _, err := client.NetworkingV1().NetworkPolicies("hive-test").Create(ctx, stale, metav1.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
		if err := p.ensureNetworkPolicies(ctx, "hive-test", "opencode-01"); err != nil {
			t.Fatal(err)
		}
		_, err := client.NetworkingV1().NetworkPolicies("hive-test").Get(ctx, "allow-registry-from-same-namespace", metav1.GetOptions{})
		if !apierrors.IsNotFound(err) {
			t.Error("stale allow-registry-from-same-namespace should be removed in open mode")
		}
	})

	t.Run("restricted", func(t *testing.T) {
		p, client := newTestProvisionerNP(t, "local", "restricted", "", false)
		stale := &networkingv1.NetworkPolicy{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "allow-registry-from-same-namespace",
				Namespace: "hive-test",
				Labels:    map[string]string{managedByLabel: managedByValue},
			},
		}
		if _, err := client.NetworkingV1().NetworkPolicies("hive-test").Create(ctx, stale, metav1.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
		if err := p.ensureNetworkPolicies(ctx, "hive-test", "opencode-01"); err != nil {
			t.Fatal(err)
		}
		_, err := client.NetworkingV1().NetworkPolicies("hive-test").Get(ctx, "allow-registry-from-same-namespace", metav1.GetOptions{})
		if !apierrors.IsNotFound(err) {
			t.Error("stale allow-registry-from-same-namespace should be removed in restricted mode")
		}
	})
}

func TestIngressDiagramUsesProvisionerPolicyBuilder(t *testing.T) {
	cases := []struct {
		name                   string
		mode                   string
		peers                  []NetworkPolicyPeer
		gateway                bool
		wantPublic, wantAgents netdiagram.State
	}{
		{"no peers", "restricted", nil, false, netdiagram.StateProblem, netdiagram.StateBlocked},
		{"namespace", "restricted", []NetworkPolicyPeer{{NamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"kubernetes.io/metadata.name": "ingress"}}}}, false, netdiagram.StatePartly, netdiagram.StateBlocked},
		{"all namespaces", "restricted", []NetworkPolicyPeer{{NamespaceSelector: &metav1.LabelSelector{}}}, false, netdiagram.StatePartly, netdiagram.StateAllowed},
		{"ip block", "restricted", []NetworkPolicyPeer{{IPBlock: &networkingv1.IPBlock{CIDR: "203.0.113.0/24"}}}, false, netdiagram.StatePartly, netdiagram.StateBlocked},
		{"gateway", "restricted-cilium", nil, true, netdiagram.StatePartly, netdiagram.StateBlocked},
		{"open", "open", nil, false, netdiagram.StateAllowed, netdiagram.StateAllowed},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			policies := buildRestrictedIngressPolicies("hive-agent", "agent", "hive-control", tc.peers, []int32{7681})
			lines := netdiagram.AnalyzeIngress("hive-agent", "hive-control", tc.mode, policies, tc.gateway, true)
			states := map[string]netdiagram.State{}
			for _, line := range lines {
				states[line.ID] = line.State
			}
			if states["public"] != tc.wantPublic || states["agents"] != tc.wantAgents {
				t.Fatalf("public=%s agents=%s", states["public"], states["agents"])
			}
		})
	}
}

func TestRestrictedSaveUsesProposedDefaultAttachDespiteStalePresetClient(t *testing.T) {
	p, _ := newTestProvisionerNP(t, "local", "open", "", false)
	ctx := context.Background()
	if err := p.store.Reserve(ctx, StoredSpec{ID: "agentid123456", Name: "agent", Namespace: "hive-agentid123456"}, "req"); err != nil {
		t.Fatal(err)
	}
	scheme := runtime.NewScheme()
	if err := v1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	preset := &v1alpha1.EgressPreset{ObjectMeta: metav1.ObjectMeta{Namespace: "agenthive", Name: "new-default"}, Spec: v1alpha1.EgressPresetSpec{Attach: "optional"}}
	p.SetDefinitionClient(fakeclient.NewClientBuilder().WithScheme(scheme).WithObjects(preset).Build(), "agenthive")
	setting := NetworkPolicySetting{Mode: "open", AgentEgress: "restricted", IngressFrom: []NetworkPolicyPeer{}}
	if _, _, err := p.SetNetworkPolicySettingsWithAttach(ctx, setting, map[string]string{"new-default": "default"}); err != nil {
		t.Fatal(err)
	}
	saved, err := p.store.GetByID(ctx, "agentid123456")
	if err != nil {
		t.Fatal(err)
	}
	if len(saved.EgressPresets) != 1 || saved.EgressPresets[0] != "new-default" {
		t.Fatalf("agent presets after transition=%v", saved.EgressPresets)
	}
}

func TestRestrictedTransitionFiltersDirectDefaultsOnlyForProxyAgents(t *testing.T) {
	p, _ := newTestProvisionerNP(t, "local", "open", "", false)
	ctx := context.Background()
	for _, spec := range []StoredSpec{
		{ID: "normalagent123", Name: "normal", Namespace: "hive-normal"},
		{ID: "proxyagent1234", Name: "proxy", Namespace: "hive-proxy", EgressProxyApplied: true},
	} {
		if err := p.store.Reserve(ctx, spec, "req"); err != nil {
			t.Fatal(err)
		}
	}
	scheme := runtime.NewScheme()
	if err := v1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	direct := &v1alpha1.EgressPreset{ObjectMeta: metav1.ObjectMeta{Namespace: "agenthive", Name: "direct"}, Spec: v1alpha1.EgressPresetSpec{Attach: "default", Egress: []networkingv1.NetworkPolicyEgressRule{
		{To: []networkingv1.NetworkPolicyPeer{{IPBlock: &networkingv1.IPBlock{CIDR: "0.0.0.0/0"}}}},
		{To: []networkingv1.NetworkPolicyPeer{{IPBlock: &networkingv1.IPBlock{CIDR: "::/0"}}}},
	}}}
	private := &v1alpha1.EgressPreset{
		ObjectMeta: metav1.ObjectMeta{Namespace: "agenthive", Name: "private"},
		Spec: v1alpha1.EgressPresetSpec{Attach: "default", Egress: []networkingv1.NetworkPolicyEgressRule{
			{To: []networkingv1.NetworkPolicyPeer{{IPBlock: &networkingv1.IPBlock{CIDR: "10.0.0.0/8"}}}},
		}},
	}
	p.SetDefinitionClient(fakeclient.NewClientBuilder().WithScheme(scheme).WithObjects(direct, private).Build(), "agenthive")
	setting := NetworkPolicySetting{Mode: "open", AgentEgress: "restricted", EgressProxyMode: "off", IngressFrom: []NetworkPolicyPeer{}}
	if _, _, err := p.SetNetworkPolicySettingsWithAttach(ctx, setting, nil); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		id   string
		want []string
	}{
		{id: "normalagent123", want: []string{"direct", "private"}},
		{id: "proxyagent1234", want: []string{"private"}},
	} {
		saved, err := p.store.GetByID(ctx, tc.id)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(saved.EgressPresets, tc.want) {
			t.Errorf("%s presets = %v, want %v", tc.id, saved.EgressPresets, tc.want)
		}
	}
}
