package instances

import (
	"strings"
	"testing"

	rbacv1 "k8s.io/api/rbac/v1"
)

func TestSandboxPermissionObjects(t *testing.T) {
	rules := []rbacv1.PolicyRule{{APIGroups: []string{"gateway.networking.k8s.io"}, Resources: []string{"httproutes"}, Verbs: []string{"get", "create"}}}
	role := sandboxPermissionRole("sandbox", "gateway-routes", rules)
	binding := sandboxPermissionBinding("sandbox", "agent-abc", "gateway-routes")
	if !strings.HasPrefix(role.Name, "agenthive-set-gateway-routes-") || role.Namespace != "sandbox" || len(role.Rules) != 1 {
		t.Fatalf("unexpected permission Role: %#v", role)
	}
	if binding.RoleRef.Kind != "Role" || binding.RoleRef.Name != role.Name || len(binding.Subjects) != 1 || binding.Subjects[0].Namespace != "agent-abc" || binding.Subjects[0].Name != "agent-sa" {
		t.Fatalf("unexpected permission RoleBinding: %#v", binding)
	}
	if SandboxPermissionRoleName("x") == SandboxPermissionRoleName("y") {
		t.Fatal("different set names collided")
	}
}
