package instances

import (
	"context"
	"reflect"
	"strings"
	"testing"

	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	kfake "k8s.io/client-go/kubernetes/fake"
	ktesting "k8s.io/client-go/testing"
)

func TestSandboxPermissionObjects(t *testing.T) {
	rules := []rbacv1.PolicyRule{{APIGroups: []string{"gateway.networking.k8s.io"}, Resources: []string{"httproutes"}, Verbs: []string{"get", "create"}}}
	role := sandboxPermissionRole("sandbox", "gateway-routes", rules)
	binding := sandboxPermissionBinding("sandbox", "agent-abc", "gateway-routes")
	self := sandboxSelfBinding("sandbox", "agenthive-controller")
	if !strings.HasPrefix(role.Name, "agenthive-set-gateway-routes-") || role.Namespace != "sandbox" || len(role.Rules) != 1 {
		t.Fatalf("unexpected permission Role: %#v", role)
	}
	if binding.RoleRef.Kind != "Role" || binding.RoleRef.Name != role.Name || len(binding.Subjects) != 1 || binding.Subjects[0].Namespace != "agent-abc" || binding.Subjects[0].Name != "agent-sa" {
		t.Fatalf("unexpected permission RoleBinding: %#v", binding)
	}
	if SandboxPermissionRoleName("x") == SandboxPermissionRoleName("y") {
		t.Fatal("different set names collided")
	}
	if self.Name != "agenthive-sandbox-rbac" || self.RoleRef.Kind != "ClusterRole" || self.Subjects[0].Name != "agenthive-controller" {
		t.Fatalf("unexpected self binding: %#v", self)
	}
}

func TestReconcileSandboxPermissionObjectsAttachDetach(t *testing.T) {
	ctx := context.Background()
	client := kfake.NewSimpleClientset()
	set := SandboxPermissionSet{Name: "routes", Rules: []rbacv1.PolicyRule{{APIGroups: []string{"gateway.networking.k8s.io"}, Resources: []string{"httproutes"}, Verbs: []string{"get"}}}}
	if err := ReconcileSandboxPermissionObjects(ctx, client, "sandbox", "agent-ns", "agenthive", "controller", []SandboxPermissionSet{set}); err != nil {
		t.Fatal(err)
	}
	name := SandboxPermissionRoleName("routes")
	role, err := client.RbacV1().Roles("sandbox").Get(ctx, name, metav1.GetOptions{})
	if err != nil || len(role.Rules) != 1 {
		t.Fatalf("role=%#v err=%v", role, err)
	}
	if _, err := client.RbacV1().RoleBindings("sandbox").Get(ctx, "agenthive-sandbox-rbac", metav1.GetOptions{}); err != nil {
		t.Fatal("self binding was not created")
	}
	if err := ReconcileSandboxPermissionObjects(ctx, client, "sandbox", "agent-ns", "agenthive", "controller", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := client.RbacV1().Roles("sandbox").Get(ctx, name, metav1.GetOptions{}); err == nil {
		t.Fatal("detached role remains")
	}
	if _, err := client.RbacV1().RoleBindings("sandbox").Get(ctx, name, metav1.GetOptions{}); err == nil {
		t.Fatal("detached binding remains")
	}
}

func TestReconcileSandboxPermissionObjectsUpdatesExactRulesAndPreservesUnmanaged(t *testing.T) {
	ctx := context.Background()
	unmanaged := &rbacv1.Role{ObjectMeta: metav1.ObjectMeta{Name: "manual", Namespace: "sandbox"}}
	client := kfake.NewSimpleClientset(unmanaged)
	set := SandboxPermissionSet{Name: "routes", Rules: []rbacv1.PolicyRule{{APIGroups: []string{"gateway.networking.k8s.io"}, Resources: []string{"httproutes"}, Verbs: []string{"get"}}}}
	if err := ReconcileSandboxPermissionObjects(ctx, client, "sandbox", "agent", "agenthive", "controller", []SandboxPermissionSet{set}); err != nil {
		t.Fatal(err)
	}
	set.Rules[0].Verbs = []string{"get", "create"}
	if err := ReconcileSandboxPermissionObjects(ctx, client, "sandbox", "agent", "agenthive", "controller", []SandboxPermissionSet{set}); err != nil {
		t.Fatal(err)
	}
	role, err := client.RbacV1().Roles("sandbox").Get(ctx, SandboxPermissionRoleName("routes"), metav1.GetOptions{})
	if err != nil || !reflect.DeepEqual(role.Rules, set.Rules) {
		t.Fatalf("role rules=%#v err=%v", role, err)
	}
	if _, err := client.RbacV1().Roles("sandbox").Get(ctx, "manual", metav1.GetOptions{}); err != nil {
		t.Fatal("unmanaged role was pruned")
	}
}

func TestReconcileNoSetsWithoutSelfBindingDoesNotList(t *testing.T) {
	client := kfake.NewSimpleClientset()
	listed := false
	client.PrependReactor("list", "roles", func(ktesting.Action) (bool, runtime.Object, error) { listed = true; return false, nil, nil })
	client.PrependReactor("list", "rolebindings", func(ktesting.Action) (bool, runtime.Object, error) { listed = true; return false, nil, nil })
	if err := ReconcileSandboxPermissionObjects(context.Background(), client, "sandbox", "agent", "agenthive", "controller", nil); err != nil {
		t.Fatal(err)
	}
	if listed {
		t.Fatal("no-sets path listed RBAC resources without self-binding")
	}
}

func TestReconcileSandboxPermissionObjectsRebindAfterDetach(t *testing.T) {
	// Applies a set, removes the set, then applies it again and asserts that
	// it rebinds cleanly without touching Roles it still manages.
	ctx := context.Background()
	client := kfake.NewSimpleClientset()
	set := SandboxPermissionSet{Name: "routes", Rules: []rbacv1.PolicyRule{{APIGroups: []string{"gateway.networking.k8s.io"}, Resources: []string{"httproutes"}, Verbs: []string{"get"}}}}

	// 1. Apply set.
	if err := ReconcileSandboxPermissionObjects(ctx, client, "sandbox", "agent-ns", "agenthive", "controller", []SandboxPermissionSet{set}); err != nil {
		t.Fatal(err)
	}
	_, _ = client.RbacV1().Roles("sandbox").Get(ctx, SandboxPermissionRoleName("routes"), metav1.GetOptions{})

	// 2. Remove set.
	if err := ReconcileSandboxPermissionObjects(ctx, client, "sandbox", "agent-ns", "agenthive", "controller", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := client.RbacV1().Roles("sandbox").Get(ctx, SandboxPermissionRoleName("routes"), metav1.GetOptions{}); err == nil {
		t.Fatal("role should be gone after detach")
	}

	// 3. Re-apply same set — should create fresh Role and RoleBinding.
	if err := ReconcileSandboxPermissionObjects(ctx, client, "sandbox", "agent-ns", "agenthive", "controller", []SandboxPermissionSet{set}); err != nil {
		t.Fatal(err)
	}
	role2, err := client.RbacV1().Roles("sandbox").Get(ctx, SandboxPermissionRoleName("routes"), metav1.GetOptions{})
	if err != nil {
		t.Fatalf("role missing after rebind: %v", err)
	}
	if len(role2.Rules) != 1 {
		t.Fatalf("rebound role rules = %#v", role2.Rules)
	}
	if _, err := client.RbacV1().RoleBindings("sandbox").Get(ctx, SandboxPermissionRoleName("routes"), metav1.GetOptions{}); err != nil {
		t.Fatal("binding missing after rebind")
	}
	if _, err := client.RbacV1().RoleBindings("sandbox").Get(ctx, "agenthive-sandbox-rbac", metav1.GetOptions{}); err != nil {
		t.Fatal("self binding missing after rebind")
	}
}

func TestReconcileCreatesSelfBindingBeforeRoleAndRejectsUnsafeStoredRule(t *testing.T) {
	ctx := context.Background()
	client := kfake.NewSimpleClientset()
	order := []string{}
	client.PrependReactor("create", "rolebindings", func(a ktesting.Action) (bool, runtime.Object, error) {
		order = append(order, "binding")
		return false, nil, nil
	})
	client.PrependReactor("create", "roles", func(a ktesting.Action) (bool, runtime.Object, error) {
		order = append(order, "role")
		return false, nil, nil
	})
	set := SandboxPermissionSet{Name: "routes", Rules: []rbacv1.PolicyRule{{APIGroups: []string{"gateway.networking.k8s.io"}, Resources: []string{"httproutes"}, Verbs: []string{"get"}}}}
	if err := ReconcileSandboxPermissionObjects(ctx, client, "sandbox", "agent", "agenthive", "controller", []SandboxPermissionSet{set}); err != nil {
		t.Fatal(err)
	}
	if len(order) < 3 || order[0] != "binding" || order[1] != "role" || order[2] != "binding" {
		t.Fatalf("creation order=%v", order)
	}
	unsafe := SandboxPermissionSet{Name: "unsafe", Rules: []rbacv1.PolicyRule{{APIGroups: []string{"*"}, Resources: []string{"*"}, Verbs: []string{"*"}}}}
	if err := ReconcileSandboxPermissionObjects(ctx, kfake.NewSimpleClientset(), "sandbox", "agent", "agenthive", "controller", []SandboxPermissionSet{unsafe}); err == nil {
		t.Fatal("unsafe ConfigMap rule was accepted")
	}
}
