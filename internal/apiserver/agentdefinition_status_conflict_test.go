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

// setupDefTest creates a seeded fake client with the given interceptor and a
// configured test server. Returns the client, the server, and the seeded
// claude definition.
func setupDefTest(ctx context.Context, t *testing.T, ifs interceptor.Funcs) (client.Client, *catalogTestServer, *v1alpha1.AgentDefinition) {
	t.Helper()
	scheme := runtime.NewScheme()
	_ = clientgoscheme.AddToScheme(scheme)
	_ = v1alpha1.AddToScheme(scheme)

	objects, claude := seedPlain(ctx, t)

	var c client.Client
	if ifs.SubResourceUpdate != nil || ifs.Update != nil || ifs.Get != nil || ifs.List != nil || ifs.Create != nil || ifs.Delete != nil {
		builder := fakeclient.NewClientBuilder().WithScheme(scheme).WithStatusSubresource(&v1alpha1.AgentDefinition{}).WithObjects(objects...)
		builder = builder.WithInterceptorFuncs(ifs)
		c = builder.Build()
	} else {
		c = fakeclient.NewClientBuilder().WithScheme(scheme).WithStatusSubresource(&v1alpha1.AgentDefinition{}).WithObjects(objects...).Build()
	}

	s := newCatalogTestServer(t)
	s.SetDefinitionClient(c)
	s.provisioner.SetDefinitionClient(c, "agenthive")
	s.authMode = AuthModeProxy
	s.authenticator = definitionTestAuth{role: "admin"}

	return c, s, claude
}

func TestSaveDefinitionStatusConflictRetry(t *testing.T) {
	ctx := context.Background()
	statusUpdates := 0
	_, s, claude := setupDefTest(ctx, t, interceptor.Funcs{
		SubResourceUpdate: func(ctx context.Context, cl client.Client, subResourceName string, obj client.Object, opts ...client.SubResourceUpdateOption) error {
			statusUpdates++
			if statusUpdates == 1 {
				return apierrors.NewConflict(schema.GroupResource{Group: "agenthive.io", Resource: "agentdefinitions"}, obj.GetName(), nil)
			}
			return cl.SubResource(subResourceName).Update(ctx, obj, opts...)
		},
	})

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
	// Verify response contains the edited spec and correct status.
	var resp definitionAdminResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if resp.Definition.Spec.Summary != "edited for conflict test" {
		t.Fatalf("response spec.Summary = %q, want edited value", resp.Definition.Spec.Summary)
	}
	if !resp.Edited {
		t.Fatal("response edited = false, want true (spec was edited)")
	}
}

func TestSaveDefinitionPersistentStatusConflict(t *testing.T) {
	ctx := context.Background()
	c, s, claude := setupDefTest(ctx, t, interceptor.Funcs{
		SubResourceUpdate: func(ctx context.Context, cl client.Client, subResourceName string, obj client.Object, opts ...client.SubResourceUpdateOption) error {
			return apierrors.NewConflict(schema.GroupResource{Group: "agenthive.io", Resource: "agentdefinitions"}, obj.GetName(), nil)
		},
	})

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
	// Verify response contains the edited spec.
	var resp definitionAdminResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if resp.Definition.Spec.Summary != "edited persistent conflict" {
		t.Fatalf("response spec.Summary = %q, want edited value", resp.Definition.Spec.Summary)
	}
	if !resp.Edited {
		t.Fatal("response edited = false, want true")
	}
	// Verify spec was saved.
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
	_, s, claude := setupDefTest(ctx, t, interceptor.Funcs{
		Update: func(ctx context.Context, cl client.WithWatch, obj client.Object, opts ...client.UpdateOption) error {
			return apierrors.NewConflict(schema.GroupResource{Group: "agenthive.io", Resource: "agentdefinitions"}, obj.GetName(), nil)
		},
	})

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
}

func TestSaveDefinitionStaleReadRetry(t *testing.T) {
	// The informer cache returns the pre-save object for the first read
	// after a save. The retry logic should handle this: the response must
	// contain the new spec (computed before any re-read), and the status
	// must be stored correctly in the end.
	ctx := context.Background()

	// Seed on a plain client to get the original objects.
	objects, claude := seedPlain(ctx, t)
	originalRV := claude.ResourceVersion

	// Keep a copy of the pre-save object (what the cache would return).
	staleCopy := claude.DeepCopy()

	// Reads after the save: the first two come from the outdated cache.
	saved, readsAfterSave := false, 0
	// Track SubResourceUpdate calls to trigger conflicts on the first status update.
	statusUpdates := 0

	scheme := runtime.NewScheme()
	_ = clientgoscheme.AddToScheme(scheme)
	_ = v1alpha1.AddToScheme(scheme)
	c := fakeclient.NewClientBuilder().WithScheme(scheme).WithStatusSubresource(&v1alpha1.AgentDefinition{}).
		WithObjects(objects...).
		WithInterceptorFuncs(interceptor.Funcs{
			Get: func(ctx context.Context, cl client.WithWatch, key types.NamespacedName, obj client.Object, opts ...client.GetOption) error {
				if saved {
					readsAfterSave++
					if readsAfterSave <= 2 {
						staleCopy.DeepCopyInto(obj.(*v1alpha1.AgentDefinition))
						return nil
					}
				}
				return cl.Get(ctx, key, obj, opts...)
			},
			Update: func(ctx context.Context, cl client.WithWatch, obj client.Object, opts ...client.UpdateOption) error {
				// The API server raises the generation on a spec change; the
				// fake client doesn't.
				obj.SetGeneration(staleCopy.Generation + 1)
				err := cl.Update(ctx, obj, opts...)
				saved = err == nil
				return err
			},
			SubResourceUpdate: func(ctx context.Context, cl client.Client, subResourceName string, obj client.Object, opts ...client.SubResourceUpdateOption) error {
				statusUpdates++
				if statusUpdates == 1 {
					// First status update conflicts, triggering a retry (which calls Get).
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
	spec.Summary = "edited stale read test"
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
	// The response must contain the NEW spec, not the stale one.
	var resp definitionAdminResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if resp.Definition.Spec.Summary != "edited stale read test" {
		t.Fatalf("response spec.Summary = %q, want edited value (stale read leaked into response)", resp.Definition.Spec.Summary)
	}
	if !resp.Edited {
		t.Fatal("response edited = false, want true")
	}
	if readsAfterSave != 3 {
		t.Fatalf("reads after the save = %d, want 3 (two outdated, one current)", readsAfterSave)
	}
	// The status must have been stored.
	var final v1alpha1.AgentDefinition
	if err := c.Get(ctx, types.NamespacedName{Namespace: "agenthive", Name: "claude"}, &final); err != nil {
		t.Fatal(err)
	}
	if final.Spec.Summary != "edited stale read test" {
		t.Fatalf("final spec.Summary = %q, want edited value", final.Spec.Summary)
	}
	if final.Status.Edited != true {
		t.Fatal("final status.Edited = false, want true")
	}
	// Resource version should have advanced from the original.
	if final.ResourceVersion == originalRV {
		t.Fatal("resource version unchanged after save + status update")
	}
}

func TestResetDefinitionStatusConflictRetry(t *testing.T) {
	ctx := context.Background()
	objects, claude := seedPlain(ctx, t)
	// Set a status value that will differ after reset so updateDefinitionStatus
	// actually calls Status().Update.
	claude.Status.NewerBuiltInAvailable = true
	// Verify the status will actually change.
	canonical, ok := agentseeds.CanonicalSeed("claude")
	if !ok {
		t.Fatal("claude is not a seed")
	}
	ed, pi, nw := agentseeds.ComputeStatus(claude, canonical)
	if claude.Status.Edited == ed && claude.Status.VersionPinnedByAdmin == pi && claude.Status.NewerBuiltInAvailable == nw {
		t.Fatal("seed status already matches computed status; conflict will not be reached")
	}

	statusUpdates := 0
	scheme := runtime.NewScheme()
	_ = clientgoscheme.AddToScheme(scheme)
	_ = v1alpha1.AddToScheme(scheme)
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
	// Verify response.
	var resp definitionAdminResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if resp.Edited {
		t.Fatal("response edited = true, want false (reset restores built-in)")
	}
}

func TestResetDefinitionPersistentStatusConflict(t *testing.T) {
	ctx := context.Background()
	objects, claude := seedPlain(ctx, t)
	// Edit the spec so the status will differ after reset.
	claude.Spec.Summary = "will be reset persistent conflict"
	// Also set NewerBuiltInAvailable so the status update is non-trivial.
	claude.Status.NewerBuiltInAvailable = true

	scheme := runtime.NewScheme()
	_ = clientgoscheme.AddToScheme(scheme)
	_ = v1alpha1.AddToScheme(scheme)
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
	// Verify the spec was reset and the response is correct.
	var resp definitionAdminResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if resp.Edited {
		t.Fatal("response edited = true, want false (reset restores built-in)")
	}
	// Verify spec was actually reset in storage.
	var saved v1alpha1.AgentDefinition
	if err := c.Get(ctx, types.NamespacedName{Namespace: "agenthive", Name: "claude"}, &saved); err != nil {
		t.Fatal(err)
	}
	// The summary should be the built-in value, not the edited one.
	if saved.Spec.Summary == "will be reset persistent conflict" {
		t.Fatal("spec was not reset: summary still contains edited value")
	}
}

func TestResetDefinitionSpecConflict(t *testing.T) {
	ctx := context.Background()
	_, s, _ := setupDefTest(ctx, t, interceptor.Funcs{
		Update: func(ctx context.Context, cl client.WithWatch, obj client.Object, opts ...client.UpdateOption) error {
			return apierrors.NewConflict(schema.GroupResource{Group: "agenthive.io", Resource: "agentdefinitions"}, obj.GetName(), nil)
		},
	})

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
	c, s, claude := setupDefTest(ctx, t, interceptor.Funcs{
		SubResourceUpdate: func(ctx context.Context, cl client.Client, subResourceName string, obj client.Object, opts ...client.SubResourceUpdateOption) error {
			return apierrors.NewConflict(schema.GroupResource{Group: "agenthive.io", Resource: "agentdefinitions"}, obj.GetName(), nil)
		},
	})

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
	// Verify response contains the spec.
	var resp definitionAdminResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if resp.Definition.Spec.DisplayName != claude.Spec.DisplayName {
		t.Fatalf("response spec.DisplayName = %q, want %q", resp.Definition.Spec.DisplayName, claude.Spec.DisplayName)
	}
	// Verify spec was saved.
	var saved v1alpha1.AgentDefinition
	if err := c.Get(ctx, types.NamespacedName{Namespace: "agenthive", Name: "i1253-custom-create"}, &saved); err != nil {
		t.Fatal(err)
	}
	if saved.Spec.DisplayName != claude.Spec.DisplayName {
		t.Fatalf("spec not saved: displayName = %q", saved.Spec.DisplayName)
	}
}
