package apiserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/agentseeds"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	fakeclient "sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
)

func marshalSpec(s v1alpha1.AgentDefinitionSpec) (string, error) {
	b, err := json.Marshal(s)
	return string(b), err
}

func jsonMarshalObj(v any) (string, error) {
	b, err := json.Marshal(v)
	return string(b), err
}

// seedPlain seeds definitions on a plain (unintercepted) fake client and returns
// the list of seeded definitions for use with WithObjects.
func seedPlain(ctx context.Context, t *testing.T) ([]client.Object, *v1alpha1.AgentDefinition) {
	t.Helper()
	scheme := runtime.NewScheme()
	_ = clientgoscheme.AddToScheme(scheme)
	_ = v1alpha1.AddToScheme(scheme)
	plain := fakeclient.NewClientBuilder().WithScheme(scheme).WithStatusSubresource(&v1alpha1.AgentDefinition{}).Build()
	if err := agentseeds.SeedDefinitions(ctx, plain, "agenthive"); err != nil {
		t.Fatal(err)
	}
	var defs v1alpha1.AgentDefinitionList
	if err := plain.List(ctx, &defs); err != nil {
		t.Fatal(err)
	}
	objects := make([]client.Object, 0, len(defs.Items))
	var claude *v1alpha1.AgentDefinition
	for i := range defs.Items {
		d := defs.Items[i].DeepCopy()
		objects = append(objects, d)
		if d.Name == "claude" {
			claude = d
		}
	}
	return objects, claude
}

func TestSaveDefinitionStatusConflictRetry(t *testing.T) {
	ctx := context.Background()
	scheme := runtime.NewScheme()
	_ = clientgoscheme.AddToScheme(scheme)
	_ = v1alpha1.AddToScheme(scheme)

	objects, claude := seedPlain(ctx, t)
	statusUpdates := 0
	c := fakeclient.NewClientBuilder().WithScheme(scheme).WithStatusSubresource(&v1alpha1.AgentDefinition{}).
		WithObjects(objects...).
		WithInterceptorFuncs(interceptor.Funcs{
			SubResourceUpdate: func(ctx context.Context, cl client.Client, subResourceName string, obj client.Object, opts ...client.SubResourceUpdateOption) error {
				statusUpdates++
				if statusUpdates == 1 {
					return apierrors.NewConflict(schema.GroupResource{Group: "agenthive.io", Resource: "agentdefinitions"}, obj.GetName(), nil)
				}
				return cl.SubResource(subResourceName).Update(ctx, obj, opts...)
			},
		}).Build()

	s := newCatalogTestServer(t)
	s.SetDefinitionClient(c)
	s.provisioner.SetDefinitionClient(c, "agenthive")
	s.authMode = AuthModeProxy
	s.authenticator = definitionTestAuth{role: "admin"}

	spec := claude.Spec
	spec.Summary = "edited for conflict test"
	body, err := marshalSpec(spec)
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodPut, "/api/agent-definitions/claude", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	s.mux.ServeHTTP(rec, r)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT status = %d, body: %s", rec.Code, rec.Body.String())
	}
	if statusUpdates < 2 {
		t.Fatalf("statusUpdates = %d, want >= 2 (retry expected)", statusUpdates)
	}
}

func TestSaveDefinitionPersistentStatusConflict(t *testing.T) {
	ctx := context.Background()
	scheme := runtime.NewScheme()
	_ = clientgoscheme.AddToScheme(scheme)
	_ = v1alpha1.AddToScheme(scheme)

	objects, claude := seedPlain(ctx, t)
	c := fakeclient.NewClientBuilder().WithScheme(scheme).WithStatusSubresource(&v1alpha1.AgentDefinition{}).
		WithObjects(objects...).
		WithInterceptorFuncs(interceptor.Funcs{
			SubResourceUpdate: func(ctx context.Context, cl client.Client, subResourceName string, obj client.Object, opts ...client.SubResourceUpdateOption) error {
				return apierrors.NewConflict(schema.GroupResource{Group: "agenthive.io", Resource: "agentdefinitions"}, obj.GetName(), nil)
			},
		}).Build()

	s := newCatalogTestServer(t)
	s.SetDefinitionClient(c)
	s.provisioner.SetDefinitionClient(c, "agenthive")
	s.authMode = AuthModeProxy
	s.authenticator = definitionTestAuth{role: "admin"}

	spec := claude.Spec
	spec.Summary = "edited persistent conflict"
	body, err := marshalSpec(spec)
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodPut, "/api/agent-definitions/claude", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	s.mux.ServeHTTP(rec, r)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT status = %d, body: %s", rec.Code, rec.Body.String())
	}
	var saved v1alpha1.AgentDefinition
	if err := c.Get(ctx, types.NamespacedName{Namespace: "agenthive", Name: "claude"}, &saved); err != nil {
		t.Fatal(err)
	}
	if saved.Spec.Summary != "edited persistent conflict" {
		t.Fatalf("spec not saved: summary = %q", saved.Spec.Summary)
	}
}

func TestSaveDefinitionSpecConflict(t *testing.T) {
	ctx := context.Background()
	scheme := runtime.NewScheme()
	_ = clientgoscheme.AddToScheme(scheme)
	_ = v1alpha1.AddToScheme(scheme)

	objects, claude := seedPlain(ctx, t)
	c := fakeclient.NewClientBuilder().WithScheme(scheme).WithStatusSubresource(&v1alpha1.AgentDefinition{}).
		WithObjects(objects...).
		WithInterceptorFuncs(interceptor.Funcs{
			Update: func(ctx context.Context, cl client.WithWatch, obj client.Object, opts ...client.UpdateOption) error {
				return apierrors.NewConflict(schema.GroupResource{Group: "agenthive.io", Resource: "agentdefinitions"}, obj.GetName(), nil)
			},
		}).Build()

	s := newCatalogTestServer(t)
	s.SetDefinitionClient(c)
	s.provisioner.SetDefinitionClient(c, "agenthive")
	s.authMode = AuthModeProxy
	s.authenticator = definitionTestAuth{role: "admin"}

	spec := claude.Spec
	spec.Summary = "edited spec conflict"
	body, err := marshalSpec(spec)
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodPut, "/api/agent-definitions/claude", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	s.mux.ServeHTTP(rec, r)
	if rec.Code != http.StatusConflict {
		t.Fatalf("PUT status = %d, body: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "modified concurrently") {
		t.Fatalf("body missing conflict message: %s", rec.Body.String())
	}
	var saved v1alpha1.AgentDefinition
	if err := c.Get(ctx, types.NamespacedName{Namespace: "agenthive", Name: "claude"}, &saved); err != nil {
		t.Fatal(err)
	}
	if saved.Spec.Summary == "edited spec conflict" {
		t.Fatal("spec was saved despite conflict")
	}
}

func TestResetDefinitionStatusConflictRetry(t *testing.T) {
	ctx := context.Background()
	scheme := runtime.NewScheme()
	_ = clientgoscheme.AddToScheme(scheme)
	_ = v1alpha1.AddToScheme(scheme)

	objects, claude := seedPlain(ctx, t)
	// Set a status value that will differ after reset so updateDefinitionStatus
	// actually calls Status().Update.
	claude.Status.NewerBuiltInAvailable = true
	statusUpdates := 0
	c := fakeclient.NewClientBuilder().WithScheme(scheme).WithStatusSubresource(&v1alpha1.AgentDefinition{}).
		WithObjects(objects...).
		WithInterceptorFuncs(interceptor.Funcs{
			SubResourceUpdate: func(ctx context.Context, cl client.Client, subResourceName string, obj client.Object, opts ...client.SubResourceUpdateOption) error {
				statusUpdates++
				if statusUpdates == 1 {
					return apierrors.NewConflict(schema.GroupResource{Group: "agenthive.io", Resource: "agentdefinitions"}, obj.GetName(), nil)
				}
				return cl.SubResource(subResourceName).Update(ctx, obj, opts...)
			},
		}).Build()

	s := newCatalogTestServer(t)
	s.SetDefinitionClient(c)
	s.provisioner.SetDefinitionClient(c, "agenthive")
	s.authMode = AuthModeProxy
	s.authenticator = definitionTestAuth{role: "admin"}

	r := httptest.NewRequest(http.MethodPost, "/api/agent-definitions/claude/reset", nil)
	rec := httptest.NewRecorder()
	s.mux.ServeHTTP(rec, r)
	if rec.Code != http.StatusOK {
		t.Fatalf("reset status = %d, body: %s", rec.Code, rec.Body.String())
	}
	if statusUpdates < 2 {
		t.Fatalf("statusUpdates = %d, want >= 2 (retry expected)", statusUpdates)
	}
}

func TestResetDefinitionPersistentStatusConflict(t *testing.T) {
	ctx := context.Background()
	scheme := runtime.NewScheme()
	_ = clientgoscheme.AddToScheme(scheme)
	_ = v1alpha1.AddToScheme(scheme)

	objects, claude := seedPlain(ctx, t)
	claude.Spec.Summary = "will be reset persistent conflict"
	c := fakeclient.NewClientBuilder().WithScheme(scheme).WithStatusSubresource(&v1alpha1.AgentDefinition{}).
		WithObjects(objects...).
		WithInterceptorFuncs(interceptor.Funcs{
			SubResourceUpdate: func(ctx context.Context, cl client.Client, subResourceName string, obj client.Object, opts ...client.SubResourceUpdateOption) error {
				return apierrors.NewConflict(schema.GroupResource{Group: "agenthive.io", Resource: "agentdefinitions"}, obj.GetName(), nil)
			},
		}).Build()

	s := newCatalogTestServer(t)
	s.SetDefinitionClient(c)
	s.provisioner.SetDefinitionClient(c, "agenthive")
	s.authMode = AuthModeProxy
	s.authenticator = definitionTestAuth{role: "admin"}

	r := httptest.NewRequest(http.MethodPost, "/api/agent-definitions/claude/reset", nil)
	rec := httptest.NewRecorder()
	s.mux.ServeHTTP(rec, r)
	if rec.Code != http.StatusOK {
		t.Fatalf("reset status = %d, body: %s", rec.Code, rec.Body.String())
	}
}

func TestResetDefinitionSpecConflict(t *testing.T) {
	ctx := context.Background()
	scheme := runtime.NewScheme()
	_ = clientgoscheme.AddToScheme(scheme)
	_ = v1alpha1.AddToScheme(scheme)

	objects, _ := seedPlain(ctx, t)
	c := fakeclient.NewClientBuilder().WithScheme(scheme).WithStatusSubresource(&v1alpha1.AgentDefinition{}).
		WithObjects(objects...).
		WithInterceptorFuncs(interceptor.Funcs{
			Update: func(ctx context.Context, cl client.WithWatch, obj client.Object, opts ...client.UpdateOption) error {
				return apierrors.NewConflict(schema.GroupResource{Group: "agenthive.io", Resource: "agentdefinitions"}, obj.GetName(), nil)
			},
		}).Build()

	s := newCatalogTestServer(t)
	s.SetDefinitionClient(c)
	s.provisioner.SetDefinitionClient(c, "agenthive")
	s.authMode = AuthModeProxy
	s.authenticator = definitionTestAuth{role: "admin"}

	r := httptest.NewRequest(http.MethodPost, "/api/agent-definitions/claude/reset", nil)
	rec := httptest.NewRecorder()
	s.mux.ServeHTTP(rec, r)
	if rec.Code != http.StatusConflict {
		t.Fatalf("reset status = %d, body: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "modified concurrently") {
		t.Fatalf("body missing conflict message: %s", rec.Body.String())
	}
}

func TestCreateDefinitionPersistentStatusConflict(t *testing.T) {
	ctx := context.Background()
	scheme := runtime.NewScheme()
	_ = clientgoscheme.AddToScheme(scheme)
	_ = v1alpha1.AddToScheme(scheme)

	objects, claude := seedPlain(ctx, t)
	c := fakeclient.NewClientBuilder().WithScheme(scheme).WithStatusSubresource(&v1alpha1.AgentDefinition{}).
		WithObjects(objects...).
		WithInterceptorFuncs(interceptor.Funcs{
			SubResourceUpdate: func(ctx context.Context, cl client.Client, subResourceName string, obj client.Object, opts ...client.SubResourceUpdateOption) error {
				return apierrors.NewConflict(schema.GroupResource{Group: "agenthive.io", Resource: "agentdefinitions"}, obj.GetName(), nil)
			},
		}).Build()

	s := newCatalogTestServer(t)
	s.SetDefinitionClient(c)
	s.provisioner.SetDefinitionClient(c, "agenthive")
	s.authMode = AuthModeProxy
	s.authenticator = definitionTestAuth{role: "admin"}

	custom := claude.DeepCopy()
	custom.Name = "i1253-custom-create"
	custom.ResourceVersion = ""
	custom.UID = ""
	custom.CreationTimestamp = metav1.Time{}
	custom.Finalizers = nil

	body, err := jsonMarshalObj(custom)
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodPost, "/api/agent-definitions", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	s.mux.ServeHTTP(rec, r)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create status = %d, body: %s", rec.Code, rec.Body.String())
	}
	var saved v1alpha1.AgentDefinition
	if err := c.Get(ctx, types.NamespacedName{Namespace: "agenthive", Name: "i1253-custom-create"}, &saved); err != nil {
		t.Fatal(err)
	}
	if saved.Spec.DisplayName != claude.Spec.DisplayName {
		t.Fatalf("spec not saved: displayName = %q", saved.Spec.DisplayName)
	}
}
