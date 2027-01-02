package apiserver

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"testing"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/instances"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/intstr"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestCheckProxyReachability(t *testing.T) {
	lookup := func(_ context.Context, host string) ([]netip.Addr, error) {
		if host != "public.example." {
			t.Fatalf("lookup host = %q", host)
		}
		return []netip.Addr{netip.MustParseAddr("8.8.8.8")}, nil
	}
	for _, tc := range []struct{ url, want string }{
		{"https://8.8.8.8/model", "ok"},
		{"https://public.example/model", "ok"},
		{"https://localhost/model", "refused"},
		{"https://192.168.1.2/model", "refused"},
		{"https://mail.example:25/model", "refused"},
	} {
		t.Run(tc.url, func(t *testing.T) {
			if got := checkProxyReachability(context.Background(), tc.url, nil, lookup); got.Result != tc.want {
				t.Fatalf("result = %q, want %q", got.Result, tc.want)
			}
		})
	}
	unknown := checkProxyReachability(context.Background(), "https://missing.example/", nil, func(context.Context, string) ([]netip.Addr, error) {
		return nil, context.DeadlineExceeded
	})
	if unknown.Result != "unknown" {
		t.Fatalf("lookup failure result = %q", unknown.Result)
	}
	blocked := checkProxyReachability(context.Background(), "https://public.example/", []netip.Prefix{netip.MustParsePrefix("8.8.8.0/24")}, lookup)
	if blocked.Result != "refused" {
		t.Fatalf("blocked result = %q", blocked.Result)
	}
}

func TestProxyModelPreviewSkipsRefusedModelWithPresetAndRemovesCredentials(t *testing.T) {
	withPreset := true
	list := []*instances.Instance{
		{Spec: instances.StoredSpec{ID: "agent1", Name: "private", EgressProxy: &withPreset, LLMBaseURL: "https://user:secret@model.internal/v1"}},
		{Spec: instances.StoredSpec{ID: "agent2", Name: "blocked", EgressProxy: &withPreset, LLMBaseURL: "https://blocked.internal/v1"}},
	}
	list[0].EffectiveEgressPresets = []string{"gateway"}
	presets := []v1alpha1.EgressPreset{{ObjectMeta: metav1.ObjectMeta{Name: "gateway"}, Spec: v1alpha1.EgressPresetSpec{Hosts: []v1alpha1.EgressPresetHost{{Names: []string{"model.internal"}, Ports: []networkingv1.NetworkPolicyPort{{Port: portValue(443)}}}}}}}
	got := (&Server{}).proxyModelUnreachable(context.Background(), list, "optional", presets, nil)
	if len(got) != 2 || got[0].ID != "agent1" || !got[0].NeedsNoProxy || strings.Contains(got[0].URL, "secret") {
		t.Fatalf("unexpected unreachable model list: %+v", got)
	}
}

func TestProxyModelNoProxyCoverageAndRequiredPreset(t *testing.T) {
	private := "https://model.internal/v1"
	selected := true
	list := []*instances.Instance{{Spec: instances.StoredSpec{ID: "agent", Name: "model", EgressProxy: &selected, LLMBaseURL: private, NoProxy: []string{"model.internal"}}}}
	preset := v1alpha1.EgressPreset{ObjectMeta: metav1.ObjectMeta{Name: "required-model"}, Spec: v1alpha1.EgressPresetSpec{Attach: "required", Hosts: []v1alpha1.EgressPresetHost{{Names: []string{"model.internal"}, Ports: []networkingv1.NetworkPolicyPort{{Port: portValue(443)}}}}}}
	server := &Server{}
	got := server.checkProxyTarget(context.Background(), private, nil, []v1alpha1.EgressPreset{preset}, nil, []string{"model.internal"}, false, nil)
	if got.Result != "opened" || got.NeedsNoProxy {
		t.Fatalf("required preset check=%+v", got)
	}
	list[0].Spec.NoProxy = nil
	preview := server.proxyModelUnreachable(context.Background(), list, "optional", []v1alpha1.EgressPreset{preset}, nil)
	if len(preview) != 1 || !preview[0].NeedsNoProxy {
		t.Fatalf("preview=%+v", preview)
	}
}

func TestProxyModelPreviewUsesPresetNoProxyNames(t *testing.T) {
	selected := true
	list := []*instances.Instance{{
		Spec:                   instances.StoredSpec{ID: "agent", Name: "model", EgressProxy: &selected, LLMBaseURL: "https://model.private.example/v1"},
		EffectiveEgressPresets: []string{"model-gateway"},
	}}
	preset := v1alpha1.EgressPreset{ObjectMeta: metav1.ObjectMeta{Name: "model-gateway"}, Spec: v1alpha1.EgressPresetSpec{
		NoProxy: []string{"model.private.example"},
		Hosts:   []v1alpha1.EgressPresetHost{{Names: []string{"model.private.example"}, Ports: []networkingv1.NetworkPolicyPort{{Port: portValue(443)}}}},
	}}
	got := (&Server{}).proxyModelUnreachable(context.Background(), list, "optional", []v1alpha1.EgressPreset{preset}, nil)
	if len(got) != 0 {
		t.Fatalf("model reachable through its preset NO_PROXY name was reported: %+v", got)
	}
}

func TestProxyTargetForPrivateAddressNeedsNoProxyEntry(t *testing.T) {
	preset := v1alpha1.EgressPreset{ObjectMeta: metav1.ObjectMeta{Name: "private-model"}, Spec: v1alpha1.EgressPresetSpec{Hosts: []v1alpha1.EgressPresetHost{{Names: []string{"model.example"}, Ports: []networkingv1.NetworkPolicyPort{{Port: portValue(443)}}}}}}
	lookup := func(context.Context, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("10.2.3.4")}, nil
	}
	server := &Server{}
	without := server.checkProxyTarget(context.Background(), "https://model.example/v1", nil, []v1alpha1.EgressPreset{preset}, []string{"private-model"}, nil, false, lookup)
	with := server.checkProxyTarget(context.Background(), "https://model.example/v1", nil, []v1alpha1.EgressPreset{preset}, []string{"private-model"}, []string{"model.example"}, false, lookup)
	if without.Result != "opened" || !without.NeedsNoProxy || with.Result != "opened" || with.NeedsNoProxy {
		t.Fatalf("without NO_PROXY=%+v with NO_PROXY=%+v", without, with)
	}
}

func TestProxyServicePresetMatchesNamespaceAndServicePort(t *testing.T) {
	ts := setupEgressPreviewServer(t)
	namespace := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "litellm", Labels: map[string]string{"team": "models"}}}
	service := &corev1.Service{ObjectMeta: metav1.ObjectMeta{Name: "litellm", Namespace: "litellm"}, Spec: corev1.ServiceSpec{Selector: map[string]string{"app": "litellm"}, Ports: []corev1.ServicePort{{Port: 443, TargetPort: intstr.FromString("tls")}}}}
	if _, err := ts.k8s.CoreV1().Namespaces().Create(context.Background(), namespace, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := ts.k8s.CoreV1().Services("litellm").Create(context.Background(), service, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	preset := v1alpha1.EgressPreset{Spec: v1alpha1.EgressPresetSpec{Egress: []networkingv1.NetworkPolicyEgressRule{{Ports: []networkingv1.NetworkPolicyPort{{Port: portValueName("tls")}}, To: []networkingv1.NetworkPolicyPeer{{NamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"team": "models"}}, PodSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": "litellm"}}}}}}}}
	if !ts.presetOpensService(context.Background(), preset, "litellm.litellm.svc", 443) || ts.presetOpensService(context.Background(), preset, "litellm.litellm.svc", 8443) {
		t.Fatal("service namespace or target port matching is incorrect")
	}
}

func TestPresetOpensTargetHonorsHostAndPort(t *testing.T) {
	preset := v1alpha1.EgressPreset{Spec: v1alpha1.EgressPresetSpec{
		Hosts:  []v1alpha1.EgressPresetHost{{Names: []string{"*.example.com"}, Ports: []networkingv1.NetworkPolicyPort{{Port: portValue(443)}}}},
		Egress: []networkingv1.NetworkPolicyEgressRule{{To: []networkingv1.NetworkPolicyPeer{{IPBlock: &networkingv1.IPBlock{CIDR: "10.0.0.0/8"}}}}},
	}}
	if !presetOpensTarget(preset, "api.example.com", 443, nil) || presetOpensTarget(preset, "api.example.com", 80, nil) {
		t.Fatal("host rule did not match only its configured port")
	}
	if !presetOpensTarget(preset, "10.1.2.3", 443, []netip.Addr{netip.MustParseAddr("10.1.2.3")}) {
		t.Fatal("CIDR rule did not match target address")
	}
}

func portValue(port int) *intstr.IntOrString        { value := intstr.FromInt(port); return &value }
func portValueName(port string) *intstr.IntOrString { value := intstr.FromString(port); return &value }

func TestCheckEgressProxyReturnsMatchingPreset(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := v1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	preset := &v1alpha1.EgressPreset{ObjectMeta: metav1.ObjectMeta{Name: "private-model", Namespace: "agenthive"}, Spec: v1alpha1.EgressPresetSpec{
		Attach: "optional", Egress: []networkingv1.NetworkPolicyEgressRule{{To: []networkingv1.NetworkPolicyPeer{{IPBlock: &networkingv1.IPBlock{CIDR: "10.0.0.0/8"}}}}},
	}}
	s := &Server{definitionClient: fake.NewClientBuilder().WithScheme(scheme).WithObjects(preset).Build(), definitionNS: "agenthive"}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/egress-proxy/check", strings.NewReader(`{"url":"https://10.2.3.4/model","egressPresets":["private-model"]}`))
	s.handleCheckEgressProxy(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"result":"opened"`) || !strings.Contains(rec.Body.String(), `"private-model"`) {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestCheckEgressProxyReturns429AtConcurrencyLimit(t *testing.T) {
	for range 10 {
		egressProxyCheckSlots <- struct{}{}
	}
	defer func() {
		for range 10 {
			<-egressProxyCheckSlots
		}
	}()
	s := &Server{}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/egress-proxy/check", strings.NewReader(`{"url":"https://8.8.8.8/","egressPresets":[]}`))
	s.handleCheckEgressProxy(rec, req)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestCheckEgressProxyReadsBodyBeforeSlot(t *testing.T) {
	for range 10 {
		egressProxyCheckSlots <- struct{}{}
	}
	defer func() {
		for range 10 {
			<-egressProxyCheckSlots
		}
	}()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/egress-proxy/check", strings.NewReader("{"))
	(&Server{}).handleCheckEgressProxy(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestCheckEgressProxyTenSlowRequestsTakeSlots(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := v1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	started := make(chan struct{}, 10)
	release := make(chan struct{})
	s := &Server{definitionClient: fake.NewClientBuilder().WithScheme(scheme).Build(), definitionNS: "agenthive", egressProxyLookup: func(context.Context, string) ([]netip.Addr, error) {
		started <- struct{}{}
		<-release
		return []netip.Addr{netip.MustParseAddr("8.8.8.8")}, nil
	}}
	body := `{"url":"https://model.example/v1","egressPresets":[]}`
	responses := make(chan int, 10)
	var wg sync.WaitGroup
	for range 10 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rec := httptest.NewRecorder()
			request := httptest.NewRequest(http.MethodPost, "/api/egress-proxy/check", strings.NewReader(body))
			s.handleCheckEgressProxy(rec, request)
			responses <- rec.Code
		}()
	}
	for range 10 {
		<-started
	}
	rec := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/api/egress-proxy/check", strings.NewReader(body))
	s.handleCheckEgressProxy(rec, request)
	if rec.Code != http.StatusTooManyRequests {
		close(release)
		wg.Wait()
		t.Fatalf("11th request status=%d body=%s", rec.Code, rec.Body.String())
	}
	close(release)
	wg.Wait()
	for range 10 {
		if code := <-responses; code != http.StatusOK {
			t.Fatalf("slow request status=%d, want %d", code, http.StatusOK)
		}
	}
}
