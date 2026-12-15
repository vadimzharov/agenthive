package main

import (
	"bytes"
	"context"
	"fmt"
	"testing"

	"github.com/vadimzharov/agenthive/internal/apiserver"
	"github.com/vadimzharov/agenthive/internal/instances"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

const testNS = "agenthive"

func TestValidateLocalAuthMode(t *testing.T) {
	for _, mode := range []apiserver.AuthMode{apiserver.AuthModeNone, apiserver.AuthModeProxy} {
		if err := validateLocalAuthMode(mode, true); err == nil {
			t.Errorf("mode %q with local auth enabled should fail", mode)
		}
	}
	for _, mode := range []apiserver.AuthMode{apiserver.AuthModeLocal, apiserver.AuthModeOIDC} {
		if err := validateLocalAuthMode(mode, true); err != nil {
			t.Errorf("mode %q with local auth enabled: %v", mode, err)
		}
	}
	if err := validateLocalAuthMode(apiserver.AuthModeNone, false); err != nil {
		t.Fatalf("disabled local auth should allow none mode: %v", err)
	}
}

func TestCapabilityMarkerStartupGateStates(t *testing.T) {
	for _, marker := range []bool{false, true} {
		for _, hasInstance := range []bool{false, true} {
			t.Run(fmt.Sprintf("marker=%v/instance=%v", marker, hasInstance), func(t *testing.T) {
				ctx := context.Background()
				cs := fake.NewSimpleClientset()
				if marker {
					_, err := cs.CoreV1().ConfigMaps(testNS).Create(ctx, &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: instances.CapabilityMigrationMarkerName, Namespace: testNS}, Data: map[string]string{instances.CapabilityMigrationMarkerKey: instances.CapabilityMigrationMarkerV1}}, metav1.CreateOptions{})
					if err != nil {
						t.Fatal(err)
					}
				}
				gvr := schema.GroupVersionResource{Group: "agenthive.io", Version: "v1alpha1", Resource: "agentinstances"}
				dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{gvr: "AgentInstanceList"})
				if hasInstance {
					_, err := dyn.Resource(gvr).Namespace(testNS).Create(ctx, &unstructured.Unstructured{Object: map[string]interface{}{"apiVersion": "agenthive.io/v1alpha1", "kind": "AgentInstance", "metadata": map[string]interface{}{"name": "instance-a"}, "spec": map[string]interface{}{"id": "bcdfghjklmnp", "name": "instance-a", "namespace": "hive-bcdfghjklmnp", "agentType": "opencode"}}}, metav1.CreateOptions{})
					if err != nil {
						t.Fatal(err)
					}
				}
				store := instances.NewStore(cs, dyn, testNS)
				err := requireCapabilityMigrationMarker(ctx, store)
				if wantErr := !marker && hasInstance; (err != nil) != wantErr {
					t.Fatalf("gate error=%v, wantErr=%v", err, wantErr)
				}
				// Fresh-install path (no marker, no instances) must create the marker.
				if !marker && !hasInstance {
					ok, err := store.CapabilityMigrationMarkerValid(ctx)
					if err != nil || !ok {
						t.Fatalf("fresh-install path did not create marker: ok=%v err=%v", ok, err)
					}
				}
			})
		}
	}
}

func TestCapabilityMarkerStartupGateAlreadyExists(t *testing.T) {
	ctx := context.Background()
	cs := fake.NewSimpleClientset()
	// Simulate another replica creating the marker between our List and Create.
	cs.PrependReactor("create", "configmaps", func(k8stesting.Action) (bool, runtime.Object, error) {
		_ = cs.Tracker().Add(&corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{Name: instances.CapabilityMigrationMarkerName, Namespace: testNS},
			Data:       map[string]string{instances.CapabilityMigrationMarkerKey: instances.CapabilityMigrationMarkerV1, "buildVersion": "other-replica"},
		})
		return true, nil, apierrors.NewAlreadyExists(schema.GroupResource{Resource: "configmaps"}, instances.CapabilityMigrationMarkerName)
	})
	gvr := schema.GroupVersionResource{Group: "agenthive.io", Version: "v1alpha1", Resource: "agentinstances"}
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{gvr: "AgentInstanceList"})
	store := instances.NewStore(cs, dyn, testNS)
	err := requireCapabilityMigrationMarker(ctx, store)
	if err != nil {
		t.Fatalf("AlreadyExists must be treated as success: %v", err)
	}
	ok, err := store.CapabilityMigrationMarkerValid(ctx)
	if err != nil || !ok {
		t.Fatalf("marker not valid after AlreadyExists: ok=%v err=%v", ok, err)
	}
}

func TestEnsureProxyTokenKeyCreatesWhenAbsent(t *testing.T) {
	cs := fake.NewSimpleClientset()
	key, err := ensureProxyTokenKey(context.Background(), cs, testNS)
	if err != nil {
		t.Fatal(err)
	}
	if len(key) != 32 {
		t.Fatalf("key length = %d, want 32", len(key))
	}
	sec, err := cs.CoreV1().Secrets(testNS).Get(context.Background(), "agenthive-proxy-token-key", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	// Stored as Data (raw bytes), byte-identical to the key in use.
	if !bytes.Equal(sec.Data["key"], key) {
		t.Fatalf("stored key differs from returned key")
	}
	if len(sec.StringData) != 0 {
		t.Fatalf("StringData must not be used for the raw key")
	}
	// A second start reuses it.
	again, err := ensureProxyTokenKey(context.Background(), cs, testNS)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(again, key) {
		t.Fatalf("second start got a different key")
	}
}

func TestEnsureProxyTokenKeyRejectsWrongLength(t *testing.T) {
	cs := fake.NewSimpleClientset(&corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: "agenthive-proxy-token-key", Namespace: testNS},
		Data:       map[string][]byte{"key": []byte("short")},
	})
	if _, err := ensureProxyTokenKey(context.Background(), cs, testNS); err == nil {
		t.Fatal("expected an error for a 5-byte key")
	}
}

func TestEnsureProxyTokenKeyAlreadyExistsRace(t *testing.T) {
	winner := bytes.Repeat([]byte{7}, 32)
	cs := fake.NewSimpleClientset()
	// Simulate another replica creating the Secret between our Get and Create.
	cs.PrependReactor("create", "secrets", func(k8stesting.Action) (bool, runtime.Object, error) {
		_ = cs.Tracker().Add(&corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Name: "agenthive-proxy-token-key", Namespace: testNS},
			Data:       map[string][]byte{"key": winner},
		})
		return true, nil, apierrors.NewAlreadyExists(schema.GroupResource{Resource: "secrets"}, "agenthive-proxy-token-key")
	})
	key, err := ensureProxyTokenKey(context.Background(), cs, testNS)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(key, winner) {
		t.Fatalf("race path must return the winner's key")
	}
}
