package instances

import (
	"crypto/sha256"
	"fmt"
	"strings"

	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const sandboxPermissionManagedBy = "agenthive"

// SandboxPermissionRoleName returns a stable, DNS-safe, collision-resistant name.
func SandboxPermissionRoleName(setName string) string {
	clean := strings.Trim(setName, "-")
	if len(clean) > 24 {
		clean = clean[:24]
	}
	sum := sha256.Sum256([]byte(setName))
	return fmt.Sprintf("agenthive-set-%s-%x", clean, sum[:4])
}

func sandboxPermissionRole(namespace, setName string, rules []rbacv1.PolicyRule) *rbacv1.Role {
	return &rbacv1.Role{ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: SandboxPermissionRoleName(setName), Labels: map[string]string{"app.kubernetes.io/managed-by": sandboxPermissionManagedBy, "agenthive.io/permission-set": setName}}, Rules: rules}
}

func sandboxPermissionBinding(namespace, agentNamespace, setName string) *rbacv1.RoleBinding {
	name := SandboxPermissionRoleName(setName)
	return &rbacv1.RoleBinding{
		ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: name, Labels: map[string]string{"app.kubernetes.io/managed-by": sandboxPermissionManagedBy, "agenthive.io/permission-set": setName}},
		RoleRef:    rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "Role", Name: name},
		Subjects:   []rbacv1.Subject{{Kind: "ServiceAccount", Name: "agent-sa", Namespace: agentNamespace}},
	}
}
