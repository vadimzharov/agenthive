package apiserver

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/instances"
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
		{Spec: instances.StoredSpec{ID: "agent1", Name: "private", EgressProxy: &withPreset, LLMBaseURL: "https://user:secret@10.2.3.4/v1"}},
		{Spec: instances.StoredSpec{ID: "agent2", Name: "blocked", EgressProxy: &withPreset, LLMBaseURL: "https://10.3.4.5/v1"}},
	}
	list[0].EffectiveEgressPresets = []string{"gateway"}
	presets := []v1alpha1.EgressPreset{{ObjectMeta: metav1.ObjectMeta{Name: "gateway"}, Spec: v1alpha1.EgressPresetSpec{Egress: []networkingv1.NetworkPolicyEgressRule{{To: []networkingv1.NetworkPolicyPeer{{IPBlock: &networkingv1.IPBlock{CIDR: "10.0.0.0/8"}}}}}}}}
	got := proxyModelUnreachable(context.Background(), list, "optional", presets)
	if len(got) != 1 || got[0].ID != "agent2" || strings.Contains(got[0].URL, "secret") {
		t.Fatalf("unexpected unreachable model list: %+v", got)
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

func portValue(port int) *intstr.IntOrString { value := intstr.FromInt(port); return &value }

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
