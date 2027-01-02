package instances

import (
	"context"
	"reflect"
	"testing"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/rest"
	ctrlfake "sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestValidateNoProxyEntries(t *testing.T) {
	for _, entry := range []string{"github.com", ".example.org", "127.0.0.1", "2001:db8::1"} {
		if err := ValidateNoProxyEntries([]string{entry}); err != nil {
			t.Errorf("valid entry %q rejected: %v", entry, err)
		}
	}
	for _, entry := range []string{"", "*.example.org", "example.org:443", "https://example.org", "10.0.0.0/8", "a.example,b.example", "bad host", ".192.0.2.1"} {
		if err := ValidateNoProxyEntries([]string{entry}); err == nil {
			t.Errorf("invalid entry %q accepted", entry)
		}
	}
	if err := ValidateNoProxyEntries(make([]string, 33)); err == nil {
		t.Fatal("accepted more than 32 entries")
	}
}

func TestEffectiveNoProxyMergesBaseOwnerAndEffectivePresets(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := v1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	definitionClient := ctrlfake.NewClientBuilder().WithScheme(scheme).WithObjects(
		&v1alpha1.EgressPreset{ObjectMeta: metav1.ObjectMeta{Namespace: "defs", Name: "chosen"}, Spec: v1alpha1.EgressPresetSpec{Attach: "optional", NoProxy: []string{"registry.internal"}}},
		&v1alpha1.EgressPreset{ObjectMeta: metav1.ObjectMeta{Namespace: "defs", Name: "required"}, Spec: v1alpha1.EgressPresetSpec{Attach: "required", NoProxy: []string{".private.example"}}},
		&v1alpha1.EgressPreset{ObjectMeta: metav1.ObjectMeta{Namespace: "defs", Name: "other"}, Spec: v1alpha1.EgressPresetSpec{Attach: "optional", NoProxy: []string{"unused.example"}}},
	).Build()
	p := &Provisioner{cfg: ProvisionerConfig{ClusterDomain: "corp.local"}, restConfig: &rest.Config{Host: "https://192.0.2.10:6443"}, definitionClient: definitionClient, definitionNS: "defs"}
	got, err := p.EffectiveNoProxy(context.Background(), StoredSpec{EgressPresets: []string{"chosen"}, NoProxy: []string{"owner.local", "LOCALHOST"}})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{".corp.local", ".private.example", ".svc", "127.0.0.1", "192.0.2.10", "::1", "localhost", "owner.local", "registry.internal"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("EffectiveNoProxy() = %v, want %v", got, want)
	}
}
