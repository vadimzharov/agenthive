package instances

import (
	"context"
	"crypto/sha256"
	"fmt"
	"strings"

	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

const sandboxPermissionManagedBy = "agenthive"

type SandboxPermissionSet struct {
	Name  string              `json:"name"`
	Rules []rbacv1.PolicyRule `json:"rules"`
}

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

// ReconcileSandboxPermissionObjects applies the exact desired set Roles and
// bindings and prunes only objects carrying AgentHive's permission-set labels.
func ReconcileSandboxPermissionObjects(ctx context.Context, client kubernetes.Interface, namespace, agentNamespace string, sets []SandboxPermissionSet) error {
	wanted := map[string]bool{}
	for _, set := range sets {
		name := SandboxPermissionRoleName(set.Name)
		wanted[name] = true
		role := sandboxPermissionRole(namespace, set.Name, set.Rules)
		current, err := client.RbacV1().Roles(namespace).Get(ctx, name, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			_, err = client.RbacV1().Roles(namespace).Create(ctx, role, metav1.CreateOptions{})
		} else if err == nil {
			role.ResourceVersion = current.ResourceVersion
			_, err = client.RbacV1().Roles(namespace).Update(ctx, role, metav1.UpdateOptions{})
		}
		if err != nil {
			return err
		}
		binding := sandboxPermissionBinding(namespace, agentNamespace, set.Name)
		old, err := client.RbacV1().RoleBindings(namespace).Get(ctx, name, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			_, err = client.RbacV1().RoleBindings(namespace).Create(ctx, binding, metav1.CreateOptions{})
		} else if err == nil {
			binding.ResourceVersion = old.ResourceVersion
			_, err = client.RbacV1().RoleBindings(namespace).Update(ctx, binding, metav1.UpdateOptions{})
		}
		if err != nil {
			return err
		}
	}
	roles, err := client.RbacV1().Roles(namespace).List(ctx, metav1.ListOptions{LabelSelector: "app.kubernetes.io/managed-by=agenthive"})
	if err != nil {
		return err
	}
	for _, role := range roles.Items {
		if role.Labels["agenthive.io/permission-set"] != "" && !wanted[role.Name] {
			if err := client.RbacV1().Roles(namespace).Delete(ctx, role.Name, metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
				return err
			}
		}
	}
	bindings, err := client.RbacV1().RoleBindings(namespace).List(ctx, metav1.ListOptions{LabelSelector: "app.kubernetes.io/managed-by=agenthive"})
	if err != nil {
		return err
	}
	for _, binding := range bindings.Items {
		if binding.Labels["agenthive.io/permission-set"] != "" && !wanted[binding.Name] {
			if err := client.RbacV1().RoleBindings(namespace).Delete(ctx, binding.Name, metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
				return err
			}
		}
	}
	return nil
}
