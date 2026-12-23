package instances

import (
	"context"
	"strings"
	"testing"

	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	kfake "k8s.io/client-go/kubernetes/fake"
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
