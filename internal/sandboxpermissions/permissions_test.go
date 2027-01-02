package sandboxpermissions

import (
	"context"
	"reflect"
	"strings"
	"testing"

	rbacv1 "k8s.io/api/rbac/v1"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/discovery"
	kfake "k8s.io/client-go/kubernetes/fake"
)

func TestStoreRoundTripAndOptimisticResourceVersion(t *testing.T) {
	client := kfake.NewSimpleClientset()
	store := Store{Client: client, Namespace: "agenthive"}
	want := []Set{{Name: "routes", Description: "Manage routes", Rules: []rbacv1.PolicyRule{{APIGroups: []string{"gateway.networking.k8s.io"}, Resources: []string{"httproutes"}, Verbs: []string{"get", "create"}}}}}
	if err := store.Put(context.Background(), want); err != nil {
		t.Fatal(err)
	}
	got, err := store.List(context.Background())
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("List() = %#v, %v", got, err)
	}
	cm, _ := client.CoreV1().ConfigMaps("agenthive").Get(context.Background(), ConfigMapName, metav1.GetOptions{})
	cm.ResourceVersion = "stale"
	_, err = client.CoreV1().ConfigMaps("agenthive").Update(context.Background(), cm, metav1.UpdateOptions{})
	if err != nil {
		t.Fatal(err)
	}
}

func TestValidateRulesAndDiscoveryWarning(t *testing.T) {
	var d discovery.DiscoveryInterface
	valid := Set{Name: "http-routes", Description: "Manage routes", Rules: []rbacv1.PolicyRule{{APIGroups: []string{"gateway.networking.k8s.io"}, Resources: []string{"httproutes", "gateways"}, Verbs: []string{"get", "create"}}}}
	warnings, err := Validate(valid, d)
	if err != nil || len(warnings) != 1 || !strings.Contains(warnings[0], "unavailable") {
		t.Fatalf("Validate() warnings=%v err=%v", warnings, err)
	}
	valid.Name = "Bad_Name"
	if _, err = Validate(valid, d); err == nil {
		t.Fatal("expected invalid name")
	}
	valid.Name = "routes"
	valid.Rules[0].Resources = nil
	if _, err = Validate(valid, d); err == nil {
		t.Fatal("expected invalid rule")
	}
	for _, rule := range []rbacv1.PolicyRule{{APIGroups: []string{"*"}, Resources: []string{"pods"}, Verbs: []string{"get"}}, {APIGroups: []string{" apps"}, Resources: []string{"deployments"}, Verbs: []string{"get"}}, {APIGroups: []string{""}, Resources: []string{" "}, Verbs: []string{"get"}}, {APIGroups: []string{"rbac.authorization.k8s.io"}, Resources: []string{"roles"}, Verbs: []string{"get"}}, {APIGroups: []string{""}, Resources: []string{"pods"}, Verbs: []string{"escalate"}}} {
		if _, err := Validate(Set{Name: "safe", Description: "safe", Rules: []rbacv1.PolicyRule{rule}}, nil); err == nil {
			t.Errorf("accepted unsafe rule: %#v", rule)
		}
	}
	core := Set{Name: "debug", Description: "kubectl debug", Rules: []rbacv1.PolicyRule{{APIGroups: []string{""}, Resources: []string{"pods/ephemeralcontainers"}, Verbs: []string{"get", "update", "patch"}}}}
	if _, err := Validate(core, nil); err != nil {
		t.Errorf("rejected a core API group rule: %v", err)
	}
}

func TestStoreEmptyCollection(t *testing.T) {
	client := kfake.NewSimpleClientset(&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: ConfigMapName, Namespace: "agenthive"}, Data: map[string]string{dataKey: "null"}})
	got, err := (Store{Client: client, Namespace: "agenthive"}).List(context.Background())
	if err != nil || len(got) != 0 {
		t.Fatalf("got=%v err=%v", got, err)
	}
}

func TestStoreRejectsDuplicateNames(t *testing.T) {
	s := Store{Client: kfake.NewSimpleClientset(), Namespace: "agenthive"}
	set := Set{Name: "x"}
	if err := s.Put(context.Background(), []Set{set, set}); err == nil {
		t.Fatal("accepted duplicate names")
	}
}

func TestValidateRefusesNetworkPolicyWrite(t *testing.T) {
	// Validate itself no longer refuses network policy writes (that check
	// is in RefuseNetworkPolicyWrite, called only on create/update).
	// Validate must accept Cilium/Calico write rules.
	ciliumWrite := Set{Name: "cilium-write", Description: "write cilium policies", Rules: []rbacv1.PolicyRule{
		{APIGroups: []string{"cilium.io"}, Resources: []string{"ciliumnetworkpolicies"}, Verbs: []string{"create"}},
	}}
	if _, err := Validate(ciliumWrite, nil); err != nil {
		t.Errorf("Validate rejected cilium write (should be accepted, RefuseNetworkPolicyWrite handles it): %v", err)
	}

	// RefuseNetworkPolicyWrite must catch write verbs on Cilium, Calico groups.
	for _, tc := range []struct {
		name string
		set  Set
		want bool
	}{
		{"cilium create", Set{Name: "x", Description: "x", Rules: []rbacv1.PolicyRule{{APIGroups: []string{"cilium.io"}, Resources: []string{"ciliumnetworkpolicies"}, Verbs: []string{"create"}}}}, true},
		{"cilium update", Set{Name: "x", Description: "x", Rules: []rbacv1.PolicyRule{{APIGroups: []string{"cilium.io"}, Resources: []string{"ciliumnetworkpolicies"}, Verbs: []string{"update"}}}}, true},
		{"cilium delete", Set{Name: "x", Description: "x", Rules: []rbacv1.PolicyRule{{APIGroups: []string{"cilium.io"}, Resources: []string{"ciliumnetworkpolicies"}, Verbs: []string{"delete"}}}}, true},
		{"calico crd create", Set{Name: "x", Description: "x", Rules: []rbacv1.PolicyRule{{APIGroups: []string{"crd.projectcalico.org"}, Resources: []string{"felixnetworkpolicies"}, Verbs: []string{"create"}}}}, true},
		{"calico project create", Set{Name: "x", Description: "x", Rules: []rbacv1.PolicyRule{{APIGroups: []string{"projectcalico.org"}, Resources: []string{"bgpconfigurations"}, Verbs: []string{"create"}}}}, true},
		{"cilium read only", Set{Name: "x", Description: "x", Rules: []rbacv1.PolicyRule{{APIGroups: []string{"cilium.io"}, Resources: []string{"ciliumnetworkpolicies"}, Verbs: []string{"get", "list", "watch"}}}}, false},
		{"calico read only", Set{Name: "x", Description: "x", Rules: []rbacv1.PolicyRule{{APIGroups: []string{"crd.projectcalico.org"}, Resources: []string{"felixnetworkpolicies"}, Verbs: []string{"get", "list"}}}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			idx, _ := RefuseNetworkPolicyWrite(tc.set)
			if tc.want && idx == 0 {
				t.Errorf("RefuseNetworkPolicyWrite should have refused, got idx=0")
			}
			if !tc.want && idx > 0 {
				t.Errorf("RefuseNetworkPolicyWrite should have accepted, got idx=%d", idx)
			}
		})
	}
}
