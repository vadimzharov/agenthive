package apiserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/instances"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

type fixedInstanceKeyResolver struct{ resolution InstanceKeyResolution }

func (f fixedInstanceKeyResolver) ResolveInstanceKey(context.Context, string) (InstanceKeyResolution, error) {
	resolution := f.resolution
	if resolution.Enabled && !resolution.HasAccess && !resolution.HasChat {
		resolution.HasAccess = true
	}
	return resolution, nil
}

func TestNonAdminCannotAllowlistAnotherOwnersPersonalTemplate(t *testing.T) {
	s := newGatingTestServer(t, instances.UserFieldGatingSettings{})
	scheme := runtime.NewScheme()
	if err := v1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	tpl := &v1alpha1.AgentTemplate{ObjectMeta: metav1.ObjectMeta{Name: "tpl-private", Namespace: ownershipTestNS}, Spec: v1alpha1.AgentTemplateSpec{Name: "Private", Owner: "local:alice", Instance: runtimeJSON([]byte(`{"agentType":"claude"}`))}}
	s.templateClient = fake.NewClientBuilder().WithScheme(scheme).WithObjects(tpl).Build()
	s.definitionNS = ownershipTestNS
	_, err := s.validateAgentHiveChildren(context.Background(), "local:bob", json.RawMessage(`{"children":{"source":"templates","templates":["private"]}}`))
	if err == nil {
		t.Fatal("non-admin was allowed to use another owner's personal template")
	}
}

func TestInstanceKeyTemplateCreateRestriction(t *testing.T) {
	s := &Server{instanceKeyResolver: fixedInstanceKeyResolver{resolution: InstanceKeyResolution{
		Exists: true, Enabled: true, ChildrenSource: "templates", ChildTemplates: []string{"allowed"},
	}}}
	r := httptest.NewRequest(http.MethodPost, "/api/instances", nil)
	r = r.WithContext(withIdentity(r.Context(), Identity{Via: "api-key", APIKeyScope: "instance", Instance: "parent"}, "user"))
	for _, tc := range []struct {
		name, templateID string
		wantAllowed      bool
	}{
		{"listed template", "allowed", true},
		{"other template", "other", false},
		{"normal create", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			got := s.checkInstanceKeyTemplateCreate(rec, r, instances.CreateRequest{TemplateID: tc.templateID})
			if got != tc.wantAllowed {
				t.Fatalf("allowed = %v, want %v", got, tc.wantAllowed)
			}
			if !tc.wantAllowed && rec.Code != http.StatusForbidden {
				t.Fatalf("status = %d, want 403", rec.Code)
			}
		})
	}
	s.instanceKeyResolver = fixedInstanceKeyResolver{resolution: InstanceKeyResolution{Exists: true, Enabled: true}}
	if !s.checkInstanceKeyTemplateCreate(httptest.NewRecorder(), r, instances.CreateRequest{}) {
		t.Fatal("any mode should retain normal create behavior")
	}
}

func TestTemplateOrchestratorUsageHidesOtherOwners(t *testing.T) {
	s := newGatingTestServer(t, instances.UserFieldGatingSettings{})
	for _, spec := range []instances.StoredSpec{
		{ID: "abcdefghjkmn", Name: "alice-worker", Namespace: "hive-abcdefghjkmn", Owner: "local:alice", Capabilities: map[string]json.RawMessage{"agenthive-access": json.RawMessage(`{"children":{"source":"templates","templates":["tpl-id"]}}`)}},
		{ID: "bcdfghjklmnp", Name: "bob-worker", Namespace: "hive-bcdfghjklmnp", Owner: "local:bob", Capabilities: map[string]json.RawMessage{"agenthive-access": json.RawMessage(`{"children":{"source":"templates","templates":["tpl-id"]}}`)}},
	} {
		if err := s.store.Reserve(context.Background(), spec, spec.Name); err != nil {
			t.Fatal(err)
		}
	}
	r := httptest.NewRequest(http.MethodGet, "/api/templates/tpl-id", nil)
	r = r.WithContext(withIdentity(r.Context(), Identity{Subject: "local:alice", Role: "user", Via: "local"}, "user"))
	visible, hidden, err := s.templateOrchestratorUsage(r, "tpl-id")
	if err != nil {
		t.Fatal(err)
	}
	if len(visible) != 1 || visible[0] != "alice-worker" || hidden != 1 {
		t.Fatalf("visible=%v hidden=%d", visible, hidden)
	}
}
