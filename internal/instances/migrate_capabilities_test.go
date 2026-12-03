package instances

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"testing"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	fake "k8s.io/client-go/kubernetes/fake"
	ktesting "k8s.io/client-go/testing"
)

// createLegacyCR writes a CR directly through the dynamic client, bypassing
// specToCR's normalization. This simulates a pre-migration CR that has flat
// fields but no capabilities map.
func createLegacyCR(t *testing.T, store *Store, id, name string, browserEnabled bool) {
	t.Helper()
	cr := &v1alpha1.AgentInstance{
		TypeMeta: metav1.TypeMeta{APIVersion: v1alpha1.GroupVersion.String(), Kind: "AgentInstance"},
		ObjectMeta: metav1.ObjectMeta{
			Name:        id,
			Namespace:   "agenthive",
			Labels:      map[string]string{instanceNameLabel: name},
			Annotations: map[string]string{requestAnnotation: "req1"},
			Generation:  1,
		},
		Spec: v1alpha1.AgentInstanceSpec{
			Name:                    name,
			ID:                      id,
			Namespace:               "hive-" + id,
			AgentType:               string(AgentOpenCode),
			Mode:                    "persistent",
			BrowserEnabled:          browserEnabled,
			CodeServerEnabled:       false,
			OpencodeTerminalEnabled: false,
			ToolboxDisabled:         true, // all caps off
			BuildkitEnabled:         false,
			RegistryEnabled:         false,
			K8sSandboxEnabled:       false,
			K8sAwarenessEnabled:     false,
			Capabilities:            nil, // pre-migration: no map
		},
		Status: v1alpha1.AgentInstanceStatus{
			ObservedGeneration: 1,
			ObservedRequest:    "req1",
			Provisioning:       false,
			ReconcileError:     "",
		},
	}
	u, err := runtime.DefaultUnstructuredConverter.ToUnstructured(cr)
	if err != nil {
		t.Fatalf("ToUnstructured: %v", err)
	}
	un := &unstructured.Unstructured{Object: u}
	un.SetAPIVersion(v1alpha1.GroupVersion.String())
	un.SetKind("AgentInstance")
	if _, err := store.crs().Create(context.Background(), un, metav1.CreateOptions{}); err != nil {
		t.Fatalf("create CR: %v", err)
	}
}

// TestMigrateCapabilitiesSkipsExisting: CR already with map → not touched.
func TestMigrateCapabilitiesSkipsExisting(t *testing.T) {
	ctx := context.Background()
	k8s := fake.NewSimpleClientset()
	dyn := newFakeDynamic()
	store := NewStore(k8s, dyn, "agenthive")

	spec := StoredSpec{
		Name:      "a",
		ID:        "bcdfghjklmnp",
		Namespace: "hive-bcdfghjklmnp",
		AgentType: AgentOpenCode,
		Mode:      "persistent",
		Capabilities: map[string]json.RawMessage{
			"browser": json.RawMessage(`{}`),
		},
	}
	if err := store.Reserve(ctx, spec, "req1"); err != nil {
		t.Fatalf("reserve: %v", err)
	}

	if err := store.MigrateCapabilitiesMap(ctx); err != nil {
		t.Fatalf("migration: %v", err)
	}

	// Map should be unchanged.
	got, err := store.Get(ctx, "a")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if len(got.Capabilities) != 1 {
		t.Fatalf("capabilities = %d entries, want 1", len(got.Capabilities))
	}
	if _, ok := got.Capabilities["browser"]; !ok {
		t.Error("browser should still be in map")
	}
}

// TestMigrateCapabilitiesAddsMapFromFlatFields: CR without map gets one.
func TestMigrateCapabilitiesAddsMapFromFlatFields(t *testing.T) {
	ctx := context.Background()
	k8s := fake.NewSimpleClientset()
	dyn := newFakeDynamic()
	store := NewStore(k8s, dyn, "agenthive")

	const id = "bcdfghjklmnq"
	createLegacyCR(t, store, id, "b", true)

	// Verify CR has nil capabilities before migration.
	crBefore, err := store.GetCR(ctx, id)
	if err != nil {
		t.Fatalf("getCR: %v", err)
	}
	if crBefore.Spec.Capabilities != nil {
		t.Fatal("expected nil capabilities before migration")
	}

	if err := store.MigrateCapabilitiesMap(ctx); err != nil {
		t.Fatalf("migration: %v", err)
	}

	got, err := store.Get(ctx, "b")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.Capabilities == nil {
		t.Fatal("capabilities should not be nil after migration")
	}
	if _, ok := got.Capabilities["browser"]; !ok {
		t.Error("browser should be in map")
	}
	// Flat fields preserved.
	if !got.BrowserEnabled {
		t.Error("BrowserEnabled should still be true")
	}
}

func TestMigrateCapabilitiesPartialMapDoesNotResurrectIgnoredFlatValues(t *testing.T) {
	ctx := context.Background()
	store := NewStore(fake.NewSimpleClientset(), newFakeDynamic(), "agenthive")
	const id = "bcdfghjklmnp"
	createLegacyCR(t, store, id, "partial", true)
	_, err := store.crs().Patch(ctx, id, types.MergePatchType, []byte(`{"spec":{"capabilities":{"browser-headless":{}}}}`), metav1.PatchOptions{})
	if err != nil {
		t.Fatal(err)
	}
	beforeCR, err := store.GetCR(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	before := crToSpec(beforeCR)
	if before.BrowserEnabled {
		t.Fatal("flat browser field should be ignored when map exists")
	}
	if err := store.MigrateCapabilitiesMap(ctx); err != nil {
		t.Fatal(err)
	}
	afterCR, err := store.GetCR(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	after := crToSpec(afterCR)
	if !reflect.DeepEqual(before.Capabilities, after.Capabilities) || before.BrowserEnabled != after.BrowserEnabled {
		t.Fatalf("effective state changed: before=%+v after=%+v", before.Capabilities, after.Capabilities)
	}
	raw, err := store.crs().Get(ctx, id, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	spec, _, _ := unstructured.NestedMap(raw.Object, "spec")
	for _, field := range capabilityLegacyFields {
		if _, ok := spec[field]; ok {
			t.Errorf("legacy field %q remains", field)
		}
	}
}

func TestMigrateCapabilitiesPreservesExtensionAndUnknownBuiltinSettings(t *testing.T) {
	ctx := context.Background()
	store := NewStore(fake.NewSimpleClientset(), newFakeDynamic(), "agenthive")
	const id = "bcdfghjklmnp"
	createLegacyCR(t, store, id, "extension", true)
	const raw = `{"spec":{"capabilities":{"browser":{"enabled":false,"custom":{"n":1}},"my-ext":{"foo":"bar"}}}}`
	if _, err := store.crs().Patch(ctx, id, types.MergePatchType, []byte(raw), metav1.PatchOptions{}); err != nil {
		t.Fatal(err)
	}
	beforeCR, err := store.GetCR(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	before := crToSpec(beforeCR)
	if err := store.MigrateCapabilitiesMap(ctx); err != nil {
		t.Fatal(err)
	}
	afterCR, err := store.GetCR(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	after := crToSpec(afterCR)
	if !sameEffectiveCapabilities(before, after) {
		t.Fatalf("effective settings changed: before=%v after=%v", before.Capabilities, after.Capabilities)
	}
	for key, want := range map[string]string{
		"my-ext":  `{"foo":"bar"}`,
		"browser": `{"custom":{"n":1},"enabled":false}`,
	} {
		var got any
		if err := json.Unmarshal(after.Capabilities[key], &got); err != nil {
			t.Fatal(err)
		}
		var expected any
		if err := json.Unmarshal([]byte(want), &expected); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, expected) {
			t.Errorf("capability %q = %#v, want %#v", key, got, expected)
		}
	}
}

func TestCapabilityMapsEqualIgnoresJSONEncoding(t *testing.T) {
	a := map[string]json.RawMessage{"ext": json.RawMessage(`{"a":1,"b":2}`)}
	b := map[string]json.RawMessage{"ext": json.RawMessage("{\"b\": 2, \"a\": 1.0}")}
	if !capabilityMapsEqual(a, b) {
		t.Fatal("semantically equal JSON capability values should compare equal")
	}
}

// TestMigrateCapabilitiesSyncStatus: in-sync CR → observedGeneration advances.
func TestMigrateCapabilitiesSyncStatus(t *testing.T) {
	ctx := context.Background()
	k8s := fake.NewSimpleClientset()
	dyn := newFakeDynamic()
	store := NewStore(k8s, dyn, "agenthive")

	const id = "bcdfghjklmnr"
	createLegacyCR(t, store, id, "c", true)

	// CR is already in-sync (observedGeneration==1, generation==1, observedRequest=="req1", no error).

	if err := store.MigrateCapabilitiesMap(ctx); err != nil {
		t.Fatalf("migration: %v", err)
	}

	// observedGeneration should have advanced to the new generation.
	crAfter, err := store.GetCR(ctx, id)
	if err != nil {
		t.Fatalf("getCR after migration: %v", err)
	}
	if crAfter.Status.ObservedGeneration != crAfter.Generation {
		t.Errorf("observedGeneration = %d, want current generation %d", crAfter.Status.ObservedGeneration, crAfter.Generation)
	}
}

// TestMigrateCapabilitiesNotSyncStatus: not-in-sync CR → observedGeneration not touched.
func TestMigrateCapabilitiesNotSyncStatus(t *testing.T) {
	ctx := context.Background()
	k8s := fake.NewSimpleClientset()
	dyn := newFakeDynamic()
	store := NewStore(k8s, dyn, "agenthive")

	const id = "bcdfghjklmns"
	createLegacyCR(t, store, id, "d", true)

	// Mark as NOT in-sync: has reconcile error.
	if err := store.UpdateStatus(ctx, id, func(st *v1alpha1.AgentInstanceStatus) {
		st.ReconcileError = "something failed"
	}); err != nil {
		t.Fatalf("update status: %v", err)
	}

	if err := store.MigrateCapabilitiesMap(ctx); err != nil {
		t.Fatalf("migration: %v", err)
	}

	crAfter, err := store.GetCR(ctx, id)
	if err != nil {
		t.Fatalf("getCR after migration: %v", err)
	}
	// observedGeneration should not have been changed by migration.
	if crAfter.Status.ObservedGeneration != 1 {
		t.Errorf("observedGeneration = %d, want 1 (unchanged for not-in-sync CR)", crAfter.Status.ObservedGeneration)
	}
}

// TestMigrateCapabilitiesIdempotent: second run changes nothing.
func TestMigrateCapabilitiesIdempotent(t *testing.T) {
	ctx := context.Background()
	k8s := fake.NewSimpleClientset()
	dyn := newFakeDynamic()
	store := NewStore(k8s, dyn, "agenthive")

	const id = "bcdfghjklmnu"
	createLegacyCR(t, store, id, "e", true)

	if err := store.MigrateCapabilitiesMap(ctx); err != nil {
		t.Fatalf("first migration: %v", err)
	}

	if err := store.MigrateCapabilitiesMap(ctx); err != nil {
		t.Fatalf("second migration: %v", err)
	}

	got, err := store.Get(ctx, "e")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.Capabilities == nil {
		t.Fatal("capabilities should not be nil")
	}
	if _, ok := got.Capabilities["browser"]; !ok {
		t.Error("browser should still be in map")
	}
	if !got.BrowserEnabled {
		t.Error("BrowserEnabled should still be true")
	}
}

// TestMigrateCapabilitiesEmptyMap: CR with all flat fields off → empty map.
func TestMigrateCapabilitiesEmptyMap(t *testing.T) {
	ctx := context.Background()
	k8s := fake.NewSimpleClientset()
	dyn := newFakeDynamic()
	store := NewStore(k8s, dyn, "agenthive")

	const id = "bcdfghjklmnv"
	createLegacyCR(t, store, id, "f", false)

	if err := store.MigrateCapabilitiesMap(ctx); err != nil {
		t.Fatalf("migration: %v", err)
	}

	got, err := store.Get(ctx, "f")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	// Should have an empty map (not nil), so the migration is idempotent.
	if got.Capabilities == nil {
		t.Fatal("capabilities should not be nil (empty map expected)")
	}
	if len(got.Capabilities) != 0 {
		t.Errorf("expected 0 capabilities, got %d", len(got.Capabilities))
	}
}

func TestMigrateCapabilitiesRetriesResourceVersionConflict(t *testing.T) {
	ctx := context.Background()
	store := NewStore(fake.NewSimpleClientset(), newFakeDynamic(), "agenthive")
	const id = "bcdfghjklmnw"
	createLegacyCR(t, store, id, "conflict", true)
	dyn := store.dyn.(*dynamicfake.FakeDynamicClient)
	patches := 0
	dyn.PrependReactor("patch", "agentinstances", func(action ktesting.Action) (bool, runtime.Object, error) {
		patches++
		if patches == 1 {
			return true, nil, apierrors.NewConflict(schema.GroupResource{Group: v1alpha1.GroupVersion.Group, Resource: "agentinstances"}, id, fmt.Errorf("concurrent spec update"))
		}
		return false, nil, nil
	})
	if err := store.MigrateCapabilitiesMap(ctx); err != nil {
		t.Fatalf("migration after conflict: %v", err)
	}
	if patches != 2 {
		t.Fatalf("patch attempts = %d, want retry after first conflict", patches)
	}
	got, err := store.Get(ctx, "conflict")
	if err != nil {
		t.Fatal(err)
	}
	if !got.BrowserEnabled || got.Capabilities == nil {
		t.Fatalf("legacy browser value was not preserved: browser=%v capabilities=%v", got.BrowserEnabled, got.Capabilities)
	}
}
