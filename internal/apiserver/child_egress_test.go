package apiserver

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/vadimzharov/agenthive/internal/instances"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic/fake"
	k8sfake "k8s.io/client-go/kubernetes/fake"
)

func TestChildEgressSelection(t *testing.T) {
	allowed := []string{"internet-only", "private-registry"}
	defaulted, rejected := childEgressSelection(nil, allowed)
	if len(rejected) != 0 || !reflect.DeepEqual(*defaulted, allowed) {
		t.Fatalf("default child selection = %v, rejected=%v", defaulted, rejected)
	}
	requested := []string{"private-registry"}
	selected, rejected := childEgressSelection(&requested, allowed)
	if len(rejected) != 0 || !reflect.DeepEqual(*selected, requested) {
		t.Fatalf("allowed child selection = %v, rejected=%v", selected, rejected)
	}
	outside := []string{"internet-only", "outside"}
	selected, rejected = childEgressSelection(&outside, allowed)
	if selected != nil || !reflect.DeepEqual(rejected, []string{"outside"}) {
		t.Fatalf("outside child selection = %v, rejected=%v", selected, rejected)
	}
}

func TestInstanceKeyChildInheritsParentAppliedProxy(t *testing.T) {
	ctx := context.Background()
	kube := k8sfake.NewSimpleClientset()
	dyn := fake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{agentInstanceGVRForTest: "AgentInstanceList"})
	settings := instances.NewAgentSettingsStore(kube, testNS)
	if err := settings.SetNetworkPolicySetting(ctx, instances.NetworkPolicySetting{Mode: "open", AgentEgress: "open", EgressProxyMode: "off"}); err != nil {
		t.Fatal(err)
	}
	cfg := instances.DefaultConfig()
	cfg.AuthMode, cfg.AgentHiveNamespace = "local", testNS
	store := instances.NewStore(kube, dyn, testNS)
	prov := instances.NewProvisioner(kube, dyn, nil, nil, store, nil, settings, nil, cfg, nil)
	parent := instances.StoredSpec{Name: "parent", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp", EgressProxyApplied: true, Capabilities: map[string]json.RawMessage{"agenthive-access": json.RawMessage(`{"enabled":true}`)}}
	if err := store.Reserve(ctx, parent, "req"); err != nil {
		t.Fatal(err)
	}
	s := &Server{provisioner: prov}
	r := httptest.NewRequest("POST", "/api/instances", strings.NewReader(`{}`))
	r = r.WithContext(withIdentity(r.Context(), Identity{Subject: "local:alice", Via: "api-key", APIKeyScope: "instance", Instance: parent.ID}, "user"))
	child := instances.CreateRequest{ParentID: parent.ID}
	if !s.applyChildEgressPolicy(httptest.NewRecorder(), r, &child) {
		t.Fatal("child inheritance rejected")
	}
	if child.EgressProxy != nil || !child.EgressProxyInherited {
		t.Fatalf("child proxy preference = %v inherited=%t", child.EgressProxy, child.EgressProxyInherited)
	}
	no := false
	child = instances.CreateRequest{ParentID: parent.ID, EgressProxy: &no}
	rec := httptest.NewRecorder()
	if s.applyChildEgressPolicy(rec, r, &child) || rec.Code != 422 {
		t.Fatalf("child proxy override accepted: status=%d body=%s", rec.Code, rec.Body.String())
	}

	plainParent := instances.StoredSpec{Name: "plain-parent", ID: "cdefghjklmnp", Namespace: "hive-cdefghjklmnp", Capabilities: map[string]json.RawMessage{"agenthive-access": json.RawMessage(`{"enabled":true}`)}}
	if err := store.Reserve(context.Background(), plainParent, "req-plain"); err != nil {
		t.Fatal(err)
	}
	child = instances.CreateRequest{ParentID: plainParent.ID}
	if !s.applyChildEgressPolicy(httptest.NewRecorder(), r, &child) {
		t.Fatal("non-proxied parent child inheritance rejected")
	}
	if child.EgressProxy != nil || child.EgressProxyInherited {
		t.Fatalf("non-proxied parent forced child proxy state: preference=%v inherited=%t", child.EgressProxy, child.EgressProxyInherited)
	}

	if err := settings.SetNetworkPolicySetting(context.Background(), instances.NetworkPolicySetting{Mode: "open", AgentEgress: "open", EgressProxyMode: "optional"}); err != nil {
		t.Fatal(err)
	}
	prov = instances.NewProvisioner(kube, dyn, nil, nil, store, nil, settings, nil, cfg, nil)
	s.provisioner = prov
	for _, tc := range []struct {
		name    string
		id      string
		pref    bool
		applied bool
	}{
		{name: "pending-on", id: "efghjklmnpqr", pref: true},
		{name: "pending-off", id: "fghjklmnpqrs", pref: false, applied: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			preference := tc.pref
			parent := instances.StoredSpec{Name: tc.name, ID: tc.id, Namespace: "hive-" + tc.id, EgressProxy: &preference, EgressProxyApplied: tc.applied, Capabilities: map[string]json.RawMessage{"agenthive-access": json.RawMessage(`{"enabled":true}`)}}
			if err := store.Reserve(context.Background(), parent, "req-"+tc.name); err != nil {
				t.Fatal(err)
			}
			request := instances.CreateRequest{ParentID: parent.ID}
			if !s.applyChildEgressPolicy(httptest.NewRecorder(), r, &request) {
				t.Fatal("pending parent child inheritance rejected")
			}
			if request.EgressProxy == nil || *request.EgressProxy != tc.pref || !request.EgressProxyInherited {
				t.Fatalf("pending child preference=%v inherited=%t", request.EgressProxy, request.EgressProxyInherited)
			}
		})
	}
}

func TestInstanceKeyCannotUpdateOwnProxyPreference(t *testing.T) {
	no := false
	req := instances.UpdateRequest{EgressProxy: &no}
	r := httptest.NewRequest("PUT", "/api/instances/parent", nil)
	r = r.WithContext(withIdentity(r.Context(), Identity{Subject: "local:alice", Via: "api-key", APIKeyScope: "instance", Instance: "parent"}, "user"))
	rec := httptest.NewRecorder()
	if rejectInstanceKeyProxyUpdate(rec, r, req) || rec.Code != 422 {
		t.Fatalf("instance key update accepted proxy preference: status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestInstanceKeyCannotSetProxyPreferenceInTemplate(t *testing.T) {
	s := newGatingTestServer(t, instances.UserFieldGatingSettings{})
	s.authMode = AuthModeLocal
	r := httptest.NewRequest("POST", "/api/templates", nil)
	r = r.WithContext(withIdentity(r.Context(), Identity{Subject: "local:alice", Via: "api-key", APIKeyScope: "instance", Instance: "parent"}, "user"))
	rec := httptest.NewRecorder()
	if !s.validateTemplateCreate(rec, r, templateRequest{Instance: json.RawMessage(`{"name":"child-template","agentType":"claude","egressProxy":true}`)}) {
		t.Fatalf("stored template proxy preference was treated as a request override: status=%d body=%s", rec.Code, rec.Body.String())
	}
}
