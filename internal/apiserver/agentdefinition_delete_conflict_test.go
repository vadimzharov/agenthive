package apiserver

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
)

func TestDeleteAgentDefinitionRetriesConflict(t *testing.T) {
	for _, tc := range []struct {
		name       string
		conflicts  int
		wantStatus int
	}{
		{name: "one conflict", conflicts: 1, wantStatus: http.StatusNoContent},
		{name: "persistent conflict", conflicts: -1, wantStatus: http.StatusConflict},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			scheme := runtime.NewScheme()
			if err := v1alpha1.AddToScheme(scheme); err != nil {
				t.Fatal(err)
			}
			def := &v1alpha1.AgentDefinition{ObjectMeta: metav1.ObjectMeta{Name: "i792-def-test", Namespace: "agenthive"}}
			updates := 0
			c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(def).WithInterceptorFuncs(interceptor.Funcs{
				Update: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.UpdateOption) error {
					updates++
					if tc.conflicts < 0 || updates <= tc.conflicts {
						return apierrors.NewConflict(schema.GroupResource{Group: "agenthive.io", Resource: "agentdefinitions"}, obj.GetName(), nil)
					}
					return c.Update(ctx, obj, opts...)
				},
			}).Build()
			s := newCatalogTestServer(t).Server
			s.SetDefinitionClient(c)
			s.authMode = AuthModeProxy
			s.authenticator = definitionTestAuth{role: "admin"}
			rec := httptest.NewRecorder()
			r := httptest.NewRequest(http.MethodDelete, "/api/agent-definitions/i792-def-test", nil)
			s.mux.ServeHTTP(rec, r)
			if rec.Code != tc.wantStatus {
				t.Fatalf("DELETE status = %d, want %d: %s", rec.Code, tc.wantStatus, rec.Body.String())
			}
			if tc.wantStatus == http.StatusNoContent {
				var got v1alpha1.AgentDefinition
				if err := c.Get(ctx, types.NamespacedName{Namespace: "agenthive", Name: def.Name}, &got); !apierrors.IsNotFound(err) {
					t.Fatalf("definition still exists (or read failed): %v", err)
				}
			} else if rec.Body.String() != "{\"error\":\"agent definition was modified concurrently, retry\"}\n" {
				t.Fatalf("persistent conflict body = %s", rec.Body.String())
			}
		})
	}
}

func TestDeleteAgentDefinitionConflictKeepsInUseResponse(t *testing.T) {
	scheme := runtime.NewScheme()
	_ = v1alpha1.AddToScheme(scheme)
	definition := &v1alpha1.AgentDefinition{ObjectMeta: metav1.ObjectMeta{Name: "i792-def-used", Namespace: "agenthive", Finalizers: []string{definitionInUseFinalizer}}}
	instance := &v1alpha1.AgentInstance{ObjectMeta: metav1.ObjectMeta{Name: "i792-agent", Namespace: "agenthive"}, Spec: v1alpha1.AgentInstanceSpec{ID: "i792-agent", Name: "i792-agent", Namespace: "hive-i792-agent", AgentType: definition.Name}}
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(definition, instance).Build()
	s := newCatalogTestServer(t).Server
	s.SetDefinitionClient(c)
	s.authMode = AuthModeProxy
	s.authenticator = definitionTestAuth{role: "admin"}
	rec := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodDelete, "/api/agent-definitions/i792-def-used", nil)
	s.mux.ServeHTTP(rec, r)
	if rec.Code != http.StatusConflict || rec.Body.String() != "{\"agents\":[{\"id\":\"i792-agent\",\"name\":\"i792-agent\",\"namespace\":\"hive-i792-agent\"}],\"definition\":\"i792-def-used\",\"error\":\"agent definition is in use\"}\n" {
		t.Fatalf("in-use response = %d %s", rec.Code, rec.Body.String())
	}
}
