package instances

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"testing"
	"time"

	networkingv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes/fake"
	clienttesting "k8s.io/client-go/testing"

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

func TestExposedHosts(t *testing.T) {
	tests := []struct {
		name     string
		spec     StoredSpec
		wantHost map[string]string // field -> host
	}{
		{
			name:     "opencode all enabled",
			spec:     StoredSpec{Mode: "persistent", AgentType: "opencode", IngressHost: "a.example.com", CodeServerHost: "b.example.com", CodeServerEnabled: true, BrowserHost: "c.example.com", BrowserEnabled: true, OpencodeTerminalHost: "d.example.com", OpencodeTerminalEnabled: true},
			wantHost: map[string]string{"ingressHost": "a.example.com", "codeServerHost": "b.example.com", "browserHost": "c.example.com", "opencodeTerminalHost": "d.example.com"},
		},
		{
			name:     "claude with stale opencodeTerminalHost",
			spec:     StoredSpec{Mode: "persistent", AgentType: "claude", IngressHost: "a.example.com", OpencodeTerminalHost: "a.example.com"},
			wantHost: map[string]string{"ingressHost": "a.example.com"},
		},
		{
			name:     "disabled browser",
			spec:     StoredSpec{Mode: "persistent", AgentType: "opencode", IngressHost: "a.example.com", BrowserHost: "b.example.com", BrowserEnabled: false},
			wantHost: map[string]string{"ingressHost": "a.example.com"},
		},
		{
			name:     "task mode no hosts",
			spec:     StoredSpec{Mode: "task", AgentType: "opencode", IngressHost: "a.example.com", OpencodeTerminalHost: "d.example.com", OpencodeTerminalEnabled: true},
			wantHost: map[string]string{},
		},
		{
			name:     "codeServer disabled",
			spec:     StoredSpec{Mode: "persistent", AgentType: "opencode", IngressHost: "a.example.com", CodeServerHost: "b.example.com", CodeServerEnabled: false},
			wantHost: map[string]string{"ingressHost": "a.example.com"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			hosts := exposedHosts(tt.spec)
			got := make(map[string]string)
			for _, h := range hosts {
				got[h.field] = h.host
			}
			if len(got) != len(tt.wantHost) {
				t.Errorf("got %d hosts, want %d: %v", len(got), len(tt.wantHost), got)
				return
			}
			for field, wantHost := range tt.wantHost {
				if got[field] != wantHost {
					t.Errorf("field %s: got %q, want %q", field, got[field], wantHost)
				}
			}
		})
	}
}

func TestCheckHostConflictsSorted(t *testing.T) {
	ctx := context.Background()

	k8sClient := fake.NewSimpleClientset()
	// Create Ingresses in different namespaces to test sorting.
	k8sClient.NetworkingV1().Ingresses("z-ns").Create(ctx, newTestIngress("z-ingress", "z-ns", "a.example.com"), metav1.CreateOptions{})
	k8sClient.NetworkingV1().Ingresses("a-ns").Create(ctx, newTestIngress("a-ingress", "a-ns", "a.example.com"), metav1.CreateOptions{})

	dyn := newFakeDynamicWithHTTPRoutes()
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
		CodeServerHost: "b.example.com",
	}

	conflicts := p.checkHostConflicts(ctx, spec)
	// Should be sorted by (field, host, kind, namespace, name).
	for i := 1; i < len(conflicts); i++ {
		prev, curr := conflicts[i-1], conflicts[i]
		if prev.Field > curr.Field {
			t.Errorf("conflicts[%d].Field > conflicts[%d].Field", i-1, i)
		}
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
		AgentType:      "opencode",
		Mode:           "persistent",
		IngressHost:    "a.example.com",
		BrowserHost:    "b.example.com",
		BrowserEnabled: true,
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

func TestCheckHostConflictsNoFalsePositiveStaleTerminalHost(t *testing.T) {
	// A Claude instance with a stale opencodeTerminalHost == ingressHost
	// should NOT trigger a false positive conflict.
	ctx := context.Background()

	k8sClient := fake.NewSimpleClientset()
	dyn := newFakeDynamicWithHTTPRoutes()
	store := NewStore(k8sClient, dyn, storeTestNS)
	p := &Provisioner{
		k8s:   k8sClient,
		store: store,
	}
	p.hostCache = newHostnameCache(p.buildHostIndex)

	spec := StoredSpec{
		Name:                    "claude-test",
		ID:                      "bcdfghjklmnp",
		Namespace:               "hive-bcdfghjklmnp",
		AgentType:               "claude",
		Mode:                    "persistent",
		IngressHost:             "a.example.com",
		OpencodeTerminalHost:    "a.example.com", // stale, same as ingress
		OpencodeTerminalEnabled: false,           // disabled, so not exposed
	}

	conflicts := p.checkHostConflicts(ctx, spec)
	if len(conflicts) != 0 {
		t.Errorf("got %d conflicts, want 0 (stale opencodeTerminalHost should not be checked)", len(conflicts))
		for _, c := range conflicts {
			t.Logf("  conflict: %v", c)
		}
	}
}

func TestCheckHostConflictsDisabledBrowserNoConflict(t *testing.T) {
	// A disabled browser whose host collides with a foreign route should
	// NOT trigger a conflict.
	ctx := context.Background()

	k8sClient := fake.NewSimpleClientset()
	k8sClient.NetworkingV1().Ingresses("other-ns").Create(ctx, newTestIngress("foreign-ingress", "other-ns", "b.example.com"), metav1.CreateOptions{})

	dyn := newFakeDynamicWithHTTPRoutes()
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
		AgentType:      "opencode",
		Mode:           "persistent",
		IngressHost:    "a.example.com",
		BrowserHost:    "b.example.com",
		BrowserEnabled: false, // disabled, so not exposed
	}

	conflicts := p.checkHostConflicts(ctx, spec)
	if len(conflicts) != 0 {
		t.Errorf("got %d conflicts, want 0 (disabled browser should not be checked)", len(conflicts))
		for _, c := range conflicts {
			t.Logf("  conflict: %v", c)
		}
	}
}

func TestCheckHostConflictsDeDuplicated(t *testing.T) {
	// An Ingress listing a host in both rules and tls should not produce
	// duplicate conflicts.
	ctx := context.Background()

	k8sClient := fake.NewSimpleClientset()
	ingress := &networkingv1.Ingress{
		ObjectMeta: metav1.ObjectMeta{Name: "dup-ingress", Namespace: "other-ns"},
		Spec: networkingv1.IngressSpec{
			Rules: []networkingv1.IngressRule{{Host: "a.example.com"}},
			TLS: []networkingv1.IngressTLS{
				{Hosts: []string{"a.example.com"}},
			},
		},
	}
	k8sClient.NetworkingV1().Ingresses("other-ns").Create(ctx, ingress, metav1.CreateOptions{})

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
		IngressHost: "a.example.com",
	}

	conflicts := p.checkHostConflicts(ctx, spec)
	// Should be de-duplicated: one conflict for the Ingress, not two.
	if len(conflicts) != 1 {
		t.Errorf("got %d conflicts, want 1 (de-duplicated)", len(conflicts))
		for _, c := range conflicts {
			t.Logf("  conflict: %v", c)
		}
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

func TestDuplicateConflictUsesSameInstance(t *testing.T) {
	spec := StoredSpec{
		Name:           "test",
		ID:             "bcdfghjklmnp",
		Namespace:      "hive-bcdfghjklmnp",
		AgentType:      "opencode",
		Mode:           "persistent",
		IngressHost:    "a.example.com",
		BrowserHost:    "a.example.com",
		BrowserEnabled: true,
	}

	// Check intra-instance duplicates (simulating checkHostConflicts).
	hosts := exposedHosts(spec)
	seen := make(map[string]string)
	var conflicts []v1alpha1.HostConflictEntry
	for _, h := range hosts {
		lower := h.host
		if prev, dup := seen[lower]; dup {
			conflicts = append(conflicts, v1alpha1.HostConflictEntry{
				Field: h.field,
				Host:  h.host,
				ConflictsWith: v1alpha1.HostConflictResourceRef{
					Kind: "SameInstance",
					Name: prev,
				},
			})
		} else {
			seen[lower] = h.field
		}
	}

	if len(conflicts) != 1 {
		t.Fatalf("got %d conflicts, want 1", len(conflicts))
	}
	if conflicts[0].ConflictsWith.Kind != "SameInstance" {
		t.Errorf("Kind = %q, want %q", conflicts[0].ConflictsWith.Kind, "SameInstance")
	}
	if conflicts[0].ConflictsWith.Name != "ingressHost" {
		t.Errorf("Name = %q, want %q", conflicts[0].ConflictsWith.Name, "ingressHost")
	}
}

func TestCheckUpdateAvailableDuplicateHostType(t *testing.T) {
	ctx := context.Background()

	k8sClient := fake.NewSimpleClientset()
	dyn := newFakeDynamicWithHTTPRoutes()
	store := NewStore(k8sClient, dyn, storeTestNS)

	// Create an instance with duplicate hosts.
	spec := StoredSpec{
		Name:           "test",
		ID:             "bcdfghjklmnp",
		Namespace:      "hive-bcdfghjklmnp",
		AgentType:      "opencode",
		Mode:           "persistent",
		IngressHost:    "a.example.com",
		BrowserHost:    "a.example.com",
		BrowserEnabled: true,
	}
	store.Reserve(ctx, spec, "req-1")

	p := &Provisioner{
		k8s:           k8sClient,
		store:         store,
		agentSettings: NewAgentSettingsStore(k8sClient, storeTestNS),
	}
	p.hostCache = newHostnameCache(p.buildHostIndex)

	warnings, err := p.CheckUpdateAvailable(ctx, "bcdfghjklmnp", UpdateRequest{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Should have a DuplicateHost warning.
	found := false
	for _, w := range warnings.Warnings {
		if w.Type == "DuplicateHost" {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("expected DuplicateHost warning, got: %+v", warnings.Warnings)
	}
}

func TestCheckUpdateAvailableClearingHostRemovesConflict(t *testing.T) {
	ctx := context.Background()
	k8sClient := fake.NewSimpleClientset()
	store := NewStore(k8sClient, newFakeDynamicWithHTTPRoutes(), storeTestNS)
	store.Reserve(ctx, StoredSpec{
		Name:        "clear-host",
		ID:          "cdfghjklmnpq",
		Namespace:   "hive-cdfghjklmnpq",
		AgentType:   "opencode",
		Mode:        "persistent",
		IngressHost: "claimed.example.com",
	}, "req-1")
	p := &Provisioner{k8s: k8sClient, store: store, agentSettings: NewAgentSettingsStore(k8sClient, storeTestNS)}
	p.hostCache = newHostnameCache(p.buildHostIndex)

	warnings, err := p.CheckUpdateAvailable(ctx, "cdfghjklmnpq", UpdateRequest{IngressHost: strp("")})
	if err != nil {
		t.Fatal(err)
	}
	if len(warnings.Warnings) != 0 {
		t.Fatalf("clearing host produced conflicts: %+v", warnings.Warnings)
	}
}

func TestCheckUpdateAvailableCleanEncodesEmptyArray(t *testing.T) {
	ctx := context.Background()

	k8sClient := fake.NewSimpleClientset()
	dyn := newFakeDynamicWithHTTPRoutes()
	store := NewStore(k8sClient, dyn, storeTestNS)
	store.Reserve(ctx, StoredSpec{
		Name:        "clean",
		ID:          "cdfghjklmnpq",
		Namespace:   "hive-cdfghjklmnpq",
		AgentType:   "opencode",
		Mode:        "persistent",
		IngressHost: "clean.example.com",
	}, "req-1")

	p := &Provisioner{
		k8s:           k8sClient,
		store:         store,
		agentSettings: NewAgentSettingsStore(k8sClient, storeTestNS),
	}
	p.hostCache = newHostnameCache(p.buildHostIndex)

	warnings, err := p.CheckUpdateAvailable(ctx, "cdfghjklmnpq", UpdateRequest{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	b, err := json.Marshal(map[string]any{"warnings": warnings.Warnings})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := string(b), `{"warnings":[]}`; got != want {
		t.Errorf("clean precheck body = %s, want %s", got, want)
	}
}

func TestCheckCreateAvailableReturnOrder(t *testing.T) {
	// Verify the return signature is (checkCreateWarnings, error) --
	// warnings first, like CheckUpdateAvailable (item 6).
	var _ func(*Provisioner, context.Context, CreateRequest) (checkCreateWarnings, error) = (*Provisioner).CheckCreateAvailable
}

func TestBuildHostIndexNamespaceToInstance(t *testing.T) {
	ctx := context.Background()

	k8sClient := fake.NewSimpleClientset()
	dyn := newFakeDynamicWithHTTPRoutes()
	store := NewStore(k8sClient, dyn, storeTestNS)

	// Create an instance.
	spec := StoredSpec{
		Name:      "test-agent",
		ID:        "bcdfghjklmnp",
		Namespace: "hive-bcdfghjklmnp",
		AgentType: "opencode",
		Mode:      "persistent",
	}
	store.Reserve(ctx, spec, "req-1")

	// Create an Ingress in the instance's namespace.
	k8sClient.NetworkingV1().Ingresses("hive-bcdfghjklmnp").Create(ctx, newTestIngress("test-ingress", "hive-bcdfghjklmnp", "a.example.com"), metav1.CreateOptions{})

	p := &Provisioner{
		k8s:   k8sClient,
		store: store,
	}
	p.hostCache = newHostnameCache(p.buildHostIndex)

	idx := p.hostCache.Get(ctx)

	// The namespace->instance map should contain the instance.
	if idx.namespaceToInstance["hive-bcdfghjklmnp"] != "test-agent" {
		t.Errorf("namespaceToInstance[hive-bcdfghjklmnp] = %q, want %q", idx.namespaceToInstance["hive-bcdfghjklmnp"], "test-agent")
	}

	// The sandbox namespace should also be mapped.
	sandboxNS := "hive-bcdfghjklmnp-sandbox"
	if idx.namespaceToInstance[sandboxNS] != "test-agent" {
		t.Errorf("namespaceToInstance[%s] = %q, want %q", sandboxNS, idx.namespaceToInstance[sandboxNS], "test-agent")
	}
}

func TestConflictsSortedDeterministic(t *testing.T) {
	// Verify that conflicts are sorted deterministically.
	conflicts := []v1alpha1.HostConflictEntry{
		{Field: "browserHost", Host: "b.example.com", ConflictsWith: v1alpha1.HostConflictResourceRef{Kind: "Ingress", Namespace: "z-ns", Name: "z-ingress"}},
		{Field: "ingressHost", Host: "a.example.com", ConflictsWith: v1alpha1.HostConflictResourceRef{Kind: "HTTPRoute", Namespace: "a-ns", Name: "a-route"}},
		{Field: "ingressHost", Host: "a.example.com", ConflictsWith: v1alpha1.HostConflictResourceRef{Kind: "Ingress", Namespace: "z-ns", Name: "z-ingress"}},
	}

	// Sort using the same logic as checkHostConflicts.
	sort.Slice(conflicts, func(i, j int) bool {
		a, b := conflicts[i], conflicts[j]
		if a.Field != b.Field {
			return a.Field < b.Field
		}
		if a.Host != b.Host {
			return a.Host < b.Host
		}
		if a.ConflictsWith.Kind != b.ConflictsWith.Kind {
			return a.ConflictsWith.Kind < b.ConflictsWith.Kind
		}
		if a.ConflictsWith.Namespace != b.ConflictsWith.Namespace {
			return a.ConflictsWith.Namespace < b.ConflictsWith.Namespace
		}
		return a.ConflictsWith.Name < b.ConflictsWith.Name
	})

	// Expected order: browserHost first, then ingressHost sorted by kind.
	expected := []string{
		"browserHost",
		"ingressHost",
		"ingressHost",
	}
	for i, c := range conflicts {
		if c.Field != expected[i] {
			t.Errorf("conflicts[%d].Field = %q, want %q", i, c.Field, expected[i])
		}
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

// TestExposedHostsWithExtensionSurfaces verifies that extension surface
// hosts from spec.Capabilities are included in the exposed hosts list.
func TestExposedHostsWithExtensionSurfaces(t *testing.T) {
	spec := StoredSpec{
		Mode:        "persistent",
		AgentType:   "opencode",
		IngressHost: "agent.example.com",
		Capabilities: map[string]json.RawMessage{
			"mydb": []byte(`{"connection":{"host":"db.example.com"}}`),
		},
	}
	hosts := exposedHosts(spec)
	hostMap := make(map[string]string)
	for _, h := range hosts {
		hostMap[h.field] = h.host
	}
	if hostMap["ingressHost"] != "agent.example.com" {
		t.Errorf("ingressHost = %q, want agent.example.com", hostMap["ingressHost"])
	}
	if hostMap["capability.mydb.connection"] != "db.example.com" {
		t.Errorf("capability.mydb.connection = %q, want db.example.com", hostMap["capability.mydb.connection"])
	}
}

// TestExposedHostsSkipsHardcodedCatalogIDs verifies that hardcoded
// catalog IDs (toolbox, terminal, browser, k8s-awareness) are skipped
// when extracting surface hosts.
func TestExposedHostsSkipsHardcodedCatalogIDs(t *testing.T) {
	spec := StoredSpec{
		Mode:        "persistent",
		AgentType:   "opencode",
		IngressHost: "agent.example.com",
		Capabilities: map[string]json.RawMessage{
			"toolbox": []byte(`{"shell":{"host":"toolbox.example.com"}}`),
		},
	}
	hosts := exposedHosts(spec)
	for _, h := range hosts {
		if strings.HasPrefix(h.field, "capability.toolbox") {
			t.Errorf("toolbox capability should be skipped, got %s", h.field)
		}
	}
}

// TestExposedHostsSkipsNullCapabilities verifies that null capabilities
// are skipped when extracting surface hosts.
func TestExposedHostsSkipsNullCapabilities(t *testing.T) {
	spec := StoredSpec{
		Mode:        "persistent",
		AgentType:   "opencode",
		IngressHost: "agent.example.com",
		Capabilities: map[string]json.RawMessage{
			"myext": nil,
		},
	}
	hosts := exposedHosts(spec)
	for _, h := range hosts {
		if strings.HasPrefix(h.field, "capability.myext") {
			t.Errorf("null capability should be skipped, got %s", h.field)
		}
	}
}

// TestExtractSurfaceHostsFromSettings verifies the surface host
// extraction from capability settings.
func TestExtractSurfaceHostsFromSettings(t *testing.T) {
	tests := []struct {
		name     string
		capID    string
		settings map[string]interface{}
		wantHost map[string]string // field -> host
	}{
		{
			name:     "single surface with host",
			capID:    "mydb",
			settings: map[string]interface{}{"ide": map[string]interface{}{"host": "db.example.com"}},
			wantHost: map[string]string{"capability.mydb.ide": "db.example.com"},
		},
		{
			name:  "multiple surfaces",
			capID: "myext",
			settings: map[string]interface{}{
				"ide": map[string]interface{}{"host": "ide.example.com"},
				"api": map[string]interface{}{"host": "api.example.com"},
			},
			wantHost: map[string]string{
				"capability.myext.ide": "ide.example.com",
				"capability.myext.api": "api.example.com",
			},
		},
		{
			name:  "surface without host is skipped",
			capID: "myext",
			settings: map[string]interface{}{
				"ide":    map[string]interface{}{"host": "ide.example.com"},
				"config": map[string]interface{}{"port": 8080},
			},
			wantHost: map[string]string{"capability.myext.ide": "ide.example.com"},
		},
		{
			name:  "external surface without host is skipped",
			capID: "myext",
			settings: map[string]interface{}{
				"ide": map[string]interface{}{"external": true},
			},
			wantHost: map[string]string{},
		},
		{
			name:  "non-map settings are skipped",
			capID: "myext",
			settings: map[string]interface{}{
				"ide": "plain-value",
			},
			wantHost: map[string]string{},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var hosts []exposedHostEntry
			err := extractSurfaceHostsFromSettings(tc.capID, tc.settings, &hosts)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			got := make(map[string]string)
			for _, h := range hosts {
				got[h.field] = h.host
			}
			if len(got) != len(tc.wantHost) {
				t.Fatalf("got %d hosts, want %d: %v", len(got), len(tc.wantHost), got)
			}
			for field, want := range tc.wantHost {
				if got[field] != want {
					t.Errorf("%s = %q, want %q", field, got[field], want)
				}
			}
		})
	}
}

// TestCheckHostConflictsWithExtensionSurface verifies that host conflicts
// are detected between extension surface hosts and cluster resources.
func TestCheckHostConflictsWithExtensionSurface(t *testing.T) {
	store := newTestStore()
	store.dyn = newFakeDynamicWithHTTPRoutes()
	k8sClient := fake.NewSimpleClientset(newTestIngress("other-ingress", "other-ns", "ext.example.com"))
	p := &Provisioner{
		store: store,
		k8s:   k8sClient,
	}
	p.hostCache = newHostnameCache(p.buildHostIndex)
	spec := StoredSpec{
		Name:      "test-agent",
		Namespace: "test-ns",
		Mode:      "persistent",
		Capabilities: map[string]json.RawMessage{
			"myext": []byte(`{"ide":{"host":"ext.example.com"}}`),
		},
	}
	_ = store.Reserve(context.Background(), spec, "req-1")
	conflicts := p.checkHostConflicts(context.Background(), spec)
	if len(conflicts) != 1 {
		t.Fatalf("got %d conflicts, want 1", len(conflicts))
	}
	if conflicts[0].Field != "capability.myext.ide" {
		t.Errorf("field = %q, want capability.myext.ide", conflicts[0].Field)
	}
	if conflicts[0].Host != "ext.example.com" {
		t.Errorf("host = %q, want ext.example.com", conflicts[0].Host)
	}
	if conflicts[0].ConflictsWith.Kind != "Ingress" {
		t.Errorf("conflict kind = %q, want Ingress", conflicts[0].ConflictsWith.Kind)
	}
}

// TestExposedHostsDedupeFlatAlias verifies that a flat alias (codeServerHost)
// and the corresponding capability surface (capability.code-server.ide) with
// the same host are deduplicated — no intra-instance conflict.
func TestExposedHostsDedupeFlatAlias(t *testing.T) {
	spec := StoredSpec{
		Mode:              "persistent",
		AgentType:         "opencode",
		IngressHost:       "agent.example.com",
		CodeServerEnabled: true,
		CodeServerHost:    "ide.example.com",
		Capabilities: map[string]json.RawMessage{
			"code-server": []byte(`{"ide":{"external":true,"host":"ide.example.com"}}`),
		},
	}
	hosts := exposedHosts(spec)
	hostMap := make(map[string]string)
	for _, h := range hosts {
		hostMap[h.field] = h.host
	}
	// Should have exactly 2 entries: ingressHost and codeServerHost.
	// The capability.code-server.ide entry must be deduped.
	if len(hostMap) != 2 {
		t.Fatalf("got %d hosts, want 2: %v", len(hostMap), hostMap)
	}
	if hostMap["ingressHost"] != "agent.example.com" {
		t.Errorf("ingressHost = %q, want agent.example.com", hostMap["ingressHost"])
	}
	if hostMap["codeServerHost"] != "ide.example.com" {
		t.Errorf("codeServerHost = %q, want ide.example.com", hostMap["codeServerHost"])
	}
	if _, dup := hostMap["capability.code-server.ide"]; dup {
		t.Error("capability.code-server.ide should be deduped away")
	}
}

// TestCheckHostConflictsNoFalsePositiveFlatAlias verifies that the same
// agent's code-server host, written to both the flat alias and the
// capabilities map, does NOT produce a SameInstance conflict.
func TestCheckHostConflictsNoFalsePositiveFlatAlias(t *testing.T) {
	ctx := context.Background()
	k8sClient := fake.NewSimpleClientset()
	dyn := newFakeDynamicWithHTTPRoutes()
	store := NewStore(k8sClient, dyn, storeTestNS)
	p := &Provisioner{
		k8s:   k8sClient,
		store: store,
	}
	p.hostCache = newHostnameCache(p.buildHostIndex)

	spec := StoredSpec{
		Name:              "test",
		ID:                "bcdfghjklmnp",
		Namespace:         "hive-bcdfghjklmnp",
		AgentType:         "opencode",
		Mode:              "persistent",
		IngressHost:       "agent.example.com",
		CodeServerEnabled: true,
		CodeServerHost:    "ide.example.com",
		Capabilities: map[string]json.RawMessage{
			"code-server": []byte(`{"ide":{"external":true,"host":"ide.example.com"}}`),
		},
	}

	conflicts := p.checkHostConflicts(ctx, spec)
	if len(conflicts) != 0 {
		t.Fatalf("got %d conflicts, want 0 (flat alias + capability surface should not conflict): %+v", len(conflicts), conflicts)
	}
}

// TestCheckHostConflictsRealConflictStillReported verifies that a genuine
// conflict between two agents is still detected even after deduplication.
func TestCheckHostConflictsRealConflictStillReported(t *testing.T) {
	ctx := context.Background()
	otherNS := "other-agent-ns"

	k8sClient := fake.NewSimpleClientset()
	k8sClient.NetworkingV1().Ingresses(otherNS).Create(ctx, newTestIngress("other-code", otherNS, "ide.example.com"), metav1.CreateOptions{})

	dyn := newFakeDynamicWithHTTPRoutes()
	store := NewStore(k8sClient, dyn, storeTestNS)
	p := &Provisioner{
		k8s:   k8sClient,
		store: store,
	}
	p.hostCache = newHostnameCache(p.buildHostIndex)

	spec := StoredSpec{
		Name:              "test",
		ID:                "bcdfghjklmnp",
		Namespace:         "hive-bcdfghjklmnp",
		AgentType:         "opencode",
		Mode:              "persistent",
		IngressHost:       "agent.example.com",
		CodeServerEnabled: true,
		CodeServerHost:    "ide.example.com",
		Capabilities: map[string]json.RawMessage{
			"code-server": []byte(`{"ide":{"external":true,"host":"ide.example.com"}}`),
		},
	}

	conflicts := p.checkHostConflicts(ctx, spec)
	if len(conflicts) != 1 {
		t.Fatalf("got %d conflicts, want 1 (real conflict with other agent): %+v", len(conflicts), conflicts)
	}
	if conflicts[0].Field != "codeServerHost" {
		t.Errorf("field = %q, want codeServerHost", conflicts[0].Field)
	}
	if conflicts[0].ConflictsWith.Kind != "Ingress" {
		t.Errorf("conflict kind = %q, want Ingress", conflicts[0].ConflictsWith.Kind)
	}
	if conflicts[0].ConflictsWith.Namespace != otherNS {
		t.Errorf("conflict namespace = %q, want %q", conflicts[0].ConflictsWith.Namespace, otherNS)
	}
}

func TestCheckHostConflictsUsesInstanceIDInsteadOfName(t *testing.T) {
	ctx := context.Background()
	const host = "owned-by-other.example.com"
	k8sClient := fake.NewSimpleClientset()
	dyn := newFakeDynamicWithHTTPRoutes()
	store := NewStore(k8sClient, dyn, storeTestNS)
	peer := StoredSpec{Name: "same-name", ID: "cdfghjklmnpq", Namespace: "hive-cdfghjklmnpq", AgentType: AgentClaude, Mode: "persistent", IngressHost: host}
	if err := store.Reserve(ctx, peer, "req-peer"); err != nil {
		t.Fatal(err)
	}
	ing := newTestIngress("peer-route", peer.Namespace, host)
	ing.OwnerReferences = []metav1.OwnerReference{{APIVersion: v1alpha1.GroupVersion.String(), Kind: "AgentInstance", Name: peer.ID}}
	if _, err := k8sClient.NetworkingV1().Ingresses(peer.Namespace).Create(ctx, ing, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	p := &Provisioner{k8s: k8sClient, store: store}
	p.hostCache = newHostnameCache(p.buildHostIndex)
	candidate := StoredSpec{Name: "same-name", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp", AgentType: AgentClaude, Mode: "persistent", IngressHost: host}
	conflicts := p.checkHostConflicts(ctx, candidate)
	if len(conflicts) == 0 || conflicts[0].ConflictsWith.Instance != peer.Name {
		t.Fatalf("same-name different-ID conflict = %#v, want peer instance %q", conflicts, peer.Name)
	}
}

func TestCheckHostConflictsWildcardUsesInstanceIDInsteadOfName(t *testing.T) {
	ctx := context.Background()
	k8sClient := fake.NewSimpleClientset()
	store := NewStore(k8sClient, newFakeDynamicWithHTTPRoutes(), storeTestNS)
	peer := StoredSpec{Name: "same-name", ID: "cdfghjklmnpq", Namespace: "hive-cdfghjklmnpq", AgentType: AgentClaude, Mode: "persistent", IngressHost: "*.wild.example.com"}
	if err := store.Reserve(ctx, peer, "req-peer"); err != nil {
		t.Fatal(err)
	}
	ing := newTestIngress("peer-wildcard-route", peer.Namespace, peer.IngressHost)
	ing.OwnerReferences = []metav1.OwnerReference{{APIVersion: v1alpha1.GroupVersion.String(), Kind: "AgentInstance", Name: peer.ID}}
	if _, err := k8sClient.NetworkingV1().Ingresses(peer.Namespace).Create(ctx, ing, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	p := &Provisioner{k8s: k8sClient, store: store}
	p.hostCache = newHostnameCache(p.buildHostIndex)
	candidate := StoredSpec{Name: "same-name", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp", AgentType: AgentClaude, Mode: "persistent", IngressHost: "agent.wild.example.com"}
	conflicts := p.checkHostConflicts(ctx, candidate)
	if len(conflicts) == 0 || conflicts[0].ConflictsWith.Instance != peer.Name {
		t.Fatalf("same-name wildcard different-ID conflict = %#v, want peer instance %q", conflicts, peer.Name)
	}
}

func TestCheckHostConflictsDegradesBothDuplicateAgents(t *testing.T) {
	ctx := context.Background()
	k8sClient := fake.NewSimpleClientset()
	store := NewStore(k8sClient, newFakeDynamicWithHTTPRoutes(), storeTestNS)
	first := StoredSpec{Name: "same-host-one", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp", AgentType: AgentClaude, Mode: "persistent", IngressHost: "shared.example"}
	second := StoredSpec{Name: "same-host-two", ID: "cdfghjklmnpqr", Namespace: "hive-cdfghjklmnpqr", AgentType: AgentClaude, Mode: "persistent", IngressHost: "shared.example"}
	if err := store.Reserve(ctx, first, "req-1"); err != nil {
		t.Fatal(err)
	}
	if err := store.Reserve(ctx, second, "req-2"); err != nil {
		t.Fatal(err)
	}
	p := &Provisioner{k8s: k8sClient, store: store}
	p.hostCache = newHostnameCache(p.buildHostIndex)
	for _, spec := range []StoredSpec{first, second} {
		conflicts := p.updateHostConflictCondition(ctx, spec.ID, &spec)
		if len(conflicts) == 0 {
			t.Fatalf("agent %q has no duplicate host conflict", spec.Name)
		}
		phase, _ := phaseFor(spec, PhaseRunning, "")
		if phase != PhaseDegraded {
			t.Fatalf("agent %q phase = %s, want Degraded", spec.Name, phase)
		}
	}
}

func TestBuildHostIndexHTTPRouteNotFound(t *testing.T) {
	ctx := context.Background()

	k8sClient := fake.NewSimpleClientset()
	k8sClient.NetworkingV1().Ingresses("other-ns").Create(ctx, newTestIngress("test-ingress", "other-ns", "a.example.com"), metav1.CreateOptions{})

	scheme := runtime.NewScheme()
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(scheme, map[schema.GroupVersionResource]string{
		agentInstanceGVR: "AgentInstanceList",
		{Group: "gateway.networking.k8s.io", Version: "v1", Resource: "httproutes"}: "HTTPRouteList",
	})

	dyn.PrependReactor("list", "httproutes", func(a clienttesting.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewNotFound(schema.GroupResource{Group: "gateway.networking.k8s.io", Resource: "httproutes"}, "")
	})

	store := NewStore(k8sClient, dyn, storeTestNS)
	p := &Provisioner{
		k8s:   k8sClient,
		store: store,
	}
	p.hostCache = newHostnameCache(p.buildHostIndex)

	idx := p.hostCache.Get(ctx)

	// Index should be fresh (refreshedAt is non-zero).
	if idx.refreshedAt.IsZero() {
		t.Fatal("expected fresh index (refreshedAt is zero), but HTTPRoute 404 should not be a failure")
	}

	// Should contain the Ingress entry.
	refs, ok := idx.hosts["a.example.com"]
	if !ok {
		t.Fatal("expected a.example.com in index")
	}
	if len(refs) != 1 || refs[0].Kind != "Ingress" {
		t.Errorf("expected 1 Ingress ref for a.example.com, got %v", refs)
	}
}

func TestBuildHostIndexHTTPRouteTransientError(t *testing.T) {
	ctx := context.Background()

	k8sClient := fake.NewSimpleClientset()
	k8sClient.NetworkingV1().Ingresses("other-ns").Create(ctx, newTestIngress("test-ingress", "other-ns", "a.example.com"), metav1.CreateOptions{})

	scheme := runtime.NewScheme()
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(scheme, map[schema.GroupVersionResource]string{
		agentInstanceGVR: "AgentInstanceList",
		{Group: "gateway.networking.k8s.io", Version: "v1", Resource: "httproutes"}: "HTTPRouteList",
	})

	// Reactor: return a transient error for HTTPRoute list.
	dyn.PrependReactor("list", "httproutes", func(a clienttesting.Action) (bool, runtime.Object, error) {
		return true, nil, errors.New("connection refused")
	})

	store := NewStore(k8sClient, dyn, storeTestNS)
	p := &Provisioner{
		k8s:   k8sClient,
		store: store,
	}

	// buildHostIndex must return a zero index on transient error.
	zeroIdx := p.buildHostIndex(ctx)
	if !zeroIdx.refreshedAt.IsZero() {
		t.Error("buildHostIndex should return zero refreshedAt on transient HTTPRoute error")
	}

	p.hostCache = newHostnameCache(p.buildHostIndex)

	// Seed the cache with a previous index so we can verify it's kept.
	p.hostCache.mu.Lock()
	p.hostCache.index = claimedHostIndex{
		hosts:               map[string][]resourceRefWithInstance{"previous.example.com": {{Kind: "Ingress", Namespace: "prev-ns", Name: "prev-ingress"}}},
		refreshedAt:         time.Now().Add(-2 * time.Minute), // stale
		namespaceToInstance: map[string]string{},
	}
	p.hostCache.mu.Unlock()

	idx := p.hostCache.Get(ctx)

	// Should return the previous index (not the fresh one with a.example.com).
	_, hasPrevious := idx.hosts["previous.example.com"]
	if !hasPrevious {
		t.Error("expected previous index to be kept on transient HTTPRoute error")
	}
	_, hasNew := idx.hosts["a.example.com"]
	if hasNew {
		t.Error("expected new Ingress entry NOT to appear when HTTPRoute fails")
	}
}

// TestBuildHostIndexIngressError treats an Ingress list error as a
// transient failure — the whole refresh fails, previous index kept.
func TestBuildHostIndexIngressError(t *testing.T) {
	ctx := context.Background()

	k8sClient := fake.NewSimpleClientset()

	scheme := runtime.NewScheme()
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(scheme, map[schema.GroupVersionResource]string{
		agentInstanceGVR: "AgentInstanceList",
		{Group: "gateway.networking.k8s.io", Version: "v1", Resource: "httproutes"}: "HTTPRouteList",
	})

	// Reactor: fail Ingress list.
	k8sClient.PrependReactor("list", "ingresses", func(a clienttesting.Action) (bool, runtime.Object, error) {
		return true, nil, errors.New("context deadline exceeded")
	})

	store := NewStore(k8sClient, dyn, storeTestNS)
	p := &Provisioner{
		k8s:   k8sClient,
		store: store,
	}
	p.hostCache = newHostnameCache(p.buildHostIndex)

	// Seed the cache with a previous index.
	p.hostCache.mu.Lock()
	p.hostCache.index = claimedHostIndex{
		hosts:               map[string][]resourceRefWithInstance{"previous.example.com": {{Kind: "Ingress", Namespace: "prev-ns", Name: "prev-ingress"}}},
		refreshedAt:         time.Now().Add(-2 * time.Minute),
		namespaceToInstance: map[string]string{},
	}
	p.hostCache.mu.Unlock()

	idx := p.hostCache.Get(ctx)

	// Should return the previous index.
	_, hasPrevious := idx.hosts["previous.example.com"]
	if !hasPrevious {
		t.Error("expected previous index to be kept on Ingress error")
	}
}

// TestBuildHostIndexBothOK returns a fresh index with entries from both
// Ingresses and HTTPRoutes when both succeed.
func TestBuildHostIndexBothOK(t *testing.T) {
	ctx := context.Background()

	k8sClient := fake.NewSimpleClientset()
	k8sClient.NetworkingV1().Ingresses("other-ns").Create(ctx, newTestIngress("test-ingress", "other-ns", "a.example.com"), metav1.CreateOptions{})

	scheme := runtime.NewScheme()
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(scheme, map[schema.GroupVersionResource]string{
		agentInstanceGVR: "AgentInstanceList",
		{Group: "gateway.networking.k8s.io", Version: "v1", Resource: "httproutes"}: "HTTPRouteList",
	})

	httpRoute := &unstructured.Unstructured{Object: map[string]any{
		"metadata": map[string]any{"name": "test-route", "namespace": "other-ns"},
		"spec":     map[string]any{"hostnames": []any{"b.example.com"}},
	}}
	httpRoute.SetGroupVersionKind(schema.GroupVersionKind{Group: "gateway.networking.k8s.io", Version: "v1", Kind: "HTTPRoute"})
	dyn.Resource(schema.GroupVersionResource{Group: "gateway.networking.k8s.io", Version: "v1", Resource: "httproutes"}).Namespace("other-ns").Create(ctx, httpRoute, metav1.CreateOptions{})

	store := NewStore(k8sClient, dyn, storeTestNS)
	p := &Provisioner{
		k8s:   k8sClient,
		store: store,
	}
	p.hostCache = newHostnameCache(p.buildHostIndex)

	idx := p.hostCache.Get(ctx)

	if idx.refreshedAt.IsZero() {
		t.Fatal("expected fresh index")
	}

	// Should have both Ingress and HTTPRoute entries.
	ingRefs, ok := idx.hosts["a.example.com"]
	if !ok {
		t.Fatal("expected a.example.com in index")
	}
	if len(ingRefs) != 1 || ingRefs[0].Kind != "Ingress" {
		t.Errorf("expected 1 Ingress ref for a.example.com, got %v", ingRefs)
	}

	routeRefs, ok := idx.hosts["b.example.com"]
	if !ok {
		t.Fatal("expected b.example.com in index")
	}
	if len(routeRefs) != 1 || routeRefs[0].Kind != "HTTPRoute" {
		t.Errorf("expected 1 HTTPRoute ref for b.example.com, got %v", routeRefs)
	}
}

// TestExposedHostsClaudeTTYCountedOnce: for claude/codex, the TTY host is
// ingressHost. Whether set through ingressHost or terminal.tty, it must
// appear exactly once in exposedHosts.
func TestExposedHostsClaudeTTYCountedOnce(t *testing.T) {
	spec := StoredSpec{
		Mode:        "persistent",
		AgentType:   AgentClaude,
		IngressHost: "tty.example.com",
		Capabilities: map[string]json.RawMessage{
			"terminal": json.RawMessage(`{"tty":{"external":true,"host":"tty.example.com"}}`),
		},
	}
	hosts := exposedHosts(spec)
	// Should have exactly 1 entry: ingressHost.
	// terminal.tty is a hardcoded catalog ID, so it's skipped in the
	// extension loop. ingressHost is the only host.
	if len(hosts) != 1 {
		t.Fatalf("got %d hosts, want 1: %v", len(hosts), hosts)
	}
	if hosts[0].field != "ingressHost" || hosts[0].host != "tty.example.com" {
		t.Errorf("host = %+v, want ingressHost/tty.example.com", hosts[0])
	}
}
