package instances

import (
	"context"
	"testing"

	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
)

func TestHostnameMatch(t *testing.T) {
	tests := []struct {
		pattern, candidate string
		want               bool
	}{
		// Exact matches (case-insensitive, already lowered by caller).
		{"foo.example.com", "foo.example.com", true},
		{"foo.example.com", "bar.example.com", false},

		// Wildcard: *.example.com matches a.example.com.
		{"*.example.com", "a.example.com", true},
		{"*.example.com", "a.b.example.com", true},
		{"*.example.com", "x.y.z.example.com", true},

		// Wildcard: *.example.com does NOT match example.com.
		{"*.example.com", "example.com", false},

		// Wildcard: *.example.com does NOT match foo.other.com.
		{"*.example.com", "foo.other.com", false},

		// Different wildcard depth.
		{"*.foo.example.com", "bar.foo.example.com", true},
		{"*.foo.example.com", "a.b.foo.example.com", true},
		{"*.foo.example.com", "foo.example.com", false},

		// Non-wildcard pattern never matches as wildcard.
		{"foo.example.com", "bar.foo.example.com", false},
	}

	for _, tt := range tests {
		got := hostnameMatch(tt.pattern, tt.candidate)
		if got != tt.want {
			t.Errorf("hostnameMatch(%q, %q) = %v, want %v", tt.pattern, tt.candidate, got, tt.want)
		}
	}
}

func TestCheckIntraInstanceDuplicates(t *testing.T) {
	tests := []struct {
		name  string
		hosts map[string]string
		wantN int
	}{
		{"no duplicates", map[string]string{"ingressHost": "a.example.com", "browserHost": "b.example.com"}, 0},
		{"duplicate", map[string]string{"ingressHost": "a.example.com", "browserHost": "a.example.com"}, 1},
		{"case insensitive", map[string]string{"ingressHost": "A.example.com", "browserHost": "a.example.com"}, 1},
		{"all same", map[string]string{"ingressHost": "x.com", "browserHost": "x.com", "codeServerHost": "x.com"}, 2},
		{"empty", map[string]string{}, 0},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := checkIntraInstanceDuplicates(tt.hosts)
			if len(got) != tt.wantN {
				t.Errorf("got %d conflicts, want %d", len(got), tt.wantN)
			}
		})
	}
}

func TestHasHostConflict(t *testing.T) {
	tests := []struct {
		name     string
		conds    []metav1.Condition
		wantBool bool
	}{
		{"no condition", []metav1.Condition{}, false},
		{"false", []metav1.Condition{{Type: "HostConflict", Status: metav1.ConditionFalse}}, false},
		{"true", []metav1.Condition{{Type: "HostConflict", Status: metav1.ConditionTrue}}, true},
		{"mixed", []metav1.Condition{
			{Type: "Applied", Status: metav1.ConditionTrue},
			{Type: "HostConflict", Status: metav1.ConditionTrue},
		}, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := hasHostConflict(tt.conds); got != tt.wantBool {
				t.Errorf("hasHostConflict = %v, want %v", got, tt.wantBool)
			}
		})
	}
}

func TestPhaseForWithHostConflict(t *testing.T) {
	runningSpec := StoredSpec{
		Name:      "test",
		ID:        "bcdfghjklmnp",
		Namespace: "hive-bcdfghjklmnp",
	}

	tests := []struct {
		name        string
		spec        StoredSpec
		workload    Phase
		workloadMsg string
		wantPhase   Phase
		wantMsg     bool // true if message should be non-empty
	}{
		{"running no conflict", runningSpec, PhaseRunning, "", PhaseRunning, false},
		{"running with conflict", func() StoredSpec {
			s := runningSpec
			s.Conditions = []metav1.Condition{{Type: "HostConflict", Status: metav1.ConditionTrue}}
			s.HostConflicts = []v1alpha1.HostConflictEntry{
				{Field: "ingressHost", Host: "a.example.com", ConflictsWith: v1alpha1.HostConflictResourceRef{Kind: "HTTPRoute", Namespace: "hive-xxxxx", Name: "other"}},
			}
			return s
		}(), PhaseRunning, "", PhaseDegraded, true},
		{"degraded workload", runningSpec, PhaseDegraded, "pod reason", PhaseDegraded, true},
		{"failed provisioning", StoredSpec{Provisioning: true, ReconcileError: "error"}, PhaseRunning, "", PhaseFailed, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			phase, msg := phaseFor(tt.spec, tt.workload, tt.workloadMsg)
			if phase != tt.wantPhase {
				t.Errorf("phase = %s, want %s", phase, tt.wantPhase)
			}
			if tt.wantMsg && msg == "" {
				t.Error("expected non-empty message")
			}
		})
	}
}

func newTestIngress(name, namespace, host string) *networkingv1.Ingress {
	return &networkingv1.Ingress{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace},
		Spec: networkingv1.IngressSpec{
			Rules: []networkingv1.IngressRule{{Host: host}},
		},
	}
}

func TestCheckHostConflictsWithFakeCluster(t *testing.T) {
	ctx := context.Background()
	ingressNS := "other-ns"

	k8sClient := fake.NewSimpleClientset()
	k8sClient.NetworkingV1().Ingresses(ingressNS).Create(ctx, newTestIngress("other-ingress", ingressNS, "a.example.com"), metav1.CreateOptions{})

	scheme := runtime.NewScheme()
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(scheme, map[schema.GroupVersionResource]string{
		agentInstanceGVR: "AgentInstanceList",
		{Group: "gateway.networking.k8s.io", Version: "v1", Resource: "httproutes"}: "HTTPRouteList",
	})
	httpRoute := &unstructured.Unstructured{Object: map[string]any{
		"metadata": map[string]any{"name": "other-route", "namespace": ingressNS},
		"spec":     map[string]any{"hostnames": []any{"b.example.com"}},
	}}
	httpRoute.SetGroupVersionKind(schema.GroupVersionKind{Group: "gateway.networking.k8s.io", Version: "v1", Kind: "HTTPRoute"})
	dyn.Resource(schema.GroupVersionResource{Group: "gateway.networking.k8s.io", Version: "v1", Resource: "httproutes"}).Namespace(ingressNS).Create(ctx, httpRoute, metav1.CreateOptions{})

	store := NewStore(k8sClient, dyn, storeTestNS)
	p := &Provisioner{
		k8s:   k8sClient,
		store: store,
	}
	p.hostCache = newHostnameCache(p.buildHostIndex)

	spec := StoredSpec{
		Name:           "test",
		ID:             "bcdfghjklmnp",
		Namespace:      "hive-bcdfghjklmnp",
		IngressHost:    "a.example.com",
		BrowserHost:    "b.example.com",
		CodeServerHost: "c.example.com",
	}

	conflicts := p.checkHostConflicts(ctx, spec)
	if len(conflicts) != 2 {
		t.Fatalf("got %d conflicts, want 2", len(conflicts))
	}

	byField := make(map[string]string)
	for _, c := range conflicts {
		byField[c.Field] = c.ConflictsWith.Kind
	}
	if byField["ingressHost"] != "Ingress" {
		t.Errorf("ingressHost conflict kind = %s, want Ingress", byField["ingressHost"])
	}
	if byField["browserHost"] != "HTTPRoute" {
		t.Errorf("browserHost conflict kind = %s, want HTTPRoute", byField["browserHost"])
	}
}

func TestCheckHostConflictsOwnNamespaceExcluded(t *testing.T) {
	ctx := context.Background()
	ownNS := "hive-bcdfghjklmnp"

	k8sClient := fake.NewSimpleClientset()
	k8sClient.NetworkingV1().Ingresses(ownNS).Create(ctx, newTestIngress("own-ingress", ownNS, "a.example.com"), metav1.CreateOptions{})

	dyn := newFakeDynamicWithHTTPRoutes()
	store := NewStore(k8sClient, dyn, storeTestNS)
	p := &Provisioner{
		k8s:   k8sClient,
		store: store,
	}
	p.hostCache = newHostnameCache(p.buildHostIndex)

	spec := StoredSpec{
		Name:        "test",
		ID:          "bcdfghjklmnp",
		Namespace:   ownNS,
		IngressHost: "a.example.com",
	}

	conflicts := p.checkHostConflicts(ctx, spec)
	if len(conflicts) != 0 {
		t.Errorf("got %d conflicts for own namespace, want 0", len(conflicts))
	}
}

func TestCheckHostConflictsWildcardMatch(t *testing.T) {
	ctx := context.Background()

	k8sClient := fake.NewSimpleClientset()
	k8sClient.NetworkingV1().Ingresses("other-ns").Create(ctx, newTestIngress("wildcard-ingress", "other-ns", "*.example.com"), metav1.CreateOptions{})

	dyn := newFakeDynamicWithHTTPRoutes()
	store := NewStore(k8sClient, dyn, storeTestNS)
	p := &Provisioner{
		k8s:   k8sClient,
		store: store,
	}
	p.hostCache = newHostnameCache(p.buildHostIndex)

	spec := StoredSpec{
		Name:        "test",
		ID:          "bcdfghjklmnp",
		Namespace:   "hive-bcdfghjklmnp",
		IngressHost: "foo.example.com",
	}

	conflicts := p.checkHostConflicts(ctx, spec)
	if len(conflicts) != 1 {
		t.Fatalf("got %d conflicts for wildcard match, want 1", len(conflicts))
	}
	if conflicts[0].ConflictsWith.Kind != "Ingress" {
		t.Errorf("conflict kind = %s, want Ingress", conflicts[0].ConflictsWith.Kind)
	}
}

func TestCheckHostConflictsCaseInsensitive(t *testing.T) {
	ctx := context.Background()

	k8sClient := fake.NewSimpleClientset()
	k8sClient.NetworkingV1().Ingresses("other-ns").Create(ctx, newTestIngress("lower-ingress", "other-ns", "foo.example.com"), metav1.CreateOptions{})

	dyn := newFakeDynamicWithHTTPRoutes()
	store := NewStore(k8sClient, dyn, storeTestNS)
	p := &Provisioner{
		k8s:   k8sClient,
		store: store,
	}
	p.hostCache = newHostnameCache(p.buildHostIndex)

	spec := StoredSpec{
		Name:        "test",
		ID:          "bcdfghjklmnp",
		Namespace:   "hive-bcdfghjklmnp",
		IngressHost: "FOO.example.com",
	}

	conflicts := p.checkHostConflicts(ctx, spec)
	if len(conflicts) != 1 {
		t.Errorf("got %d conflicts for case-insensitive match, want 1", len(conflicts))
	}
}

func TestFormatHostConflicts(t *testing.T) {
	conflicts := []v1alpha1.HostConflictEntry{
		{Field: "ingressHost", Host: "a.example.com", ConflictsWith: v1alpha1.HostConflictResourceRef{
			Kind: "HTTPRoute", Namespace: "hive-xxxxx", Name: "other", Instance: "other-agent",
		}},
		{Field: "browserHost", Host: "b.example.com", ConflictsWith: v1alpha1.HostConflictResourceRef{
			Kind: "Ingress", Namespace: "other-ns", Name: "ext-ingress",
		}},
	}

	msg := formatHostConflicts(conflicts)
	if msg == "" {
		t.Fatal("expected non-empty message")
	}
	// Should mention both conflicts.
	if len(msg) < 50 {
		t.Errorf("message too short: %s", msg)
	}
}

// newFakeDynamicWithHTTPRoutes returns a fake dynamic client that knows both
// AgentInstance and HTTPRoute resources, for tests that need buildHostIndex.
func newFakeDynamicWithHTTPRoutes() *dynamicfake.FakeDynamicClient {
	return dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{
		agentInstanceGVR: "AgentInstanceList",
		{Group: "gateway.networking.k8s.io", Version: "v1", Resource: "httproutes"}: "HTTPRouteList",
	})
}
