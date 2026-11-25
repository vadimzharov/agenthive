package instances

import (
	"context"
	"fmt"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// allowedClusterRoles is the set of ClusterRoles that AgentHive is allowed
// to bind to. Initially only agenthive-sandbox, which AgentHive holds
// bind on (charts/agenthive/templates/clusterrole.yaml). Configurable
// via chart values in the future.
var allowedClusterRoles = map[string]struct{}{
	"agenthive-sandbox": {},
}

// ensureCapabilityRBAC creates a RoleBinding in the capability namespace
// from the agent's ServiceAccount to the declared ClusterRole. Validation
// accepts only ClusterRole names in the allowlist (initially agenthive-sandbox).
// Inline role.rules are refused (not supported until #192).
func (p *Provisioner) ensureCapabilityRBAC(ctx context.Context, spec StoredSpec, cap *v1alpha1.AgentCapability, capNS string) error {
	if cap.Spec.Agent == nil || cap.Spec.Agent.Role == nil {
		return nil
	}

	role := cap.Spec.Agent.Role

	// Inline rules are not supported until #192.
	if len(role.Rules) > 0 {
		return fmt.Errorf("capability %q: inline role.rules are not supported until #192", cap.Name)
	}

	if role.ClusterRole == "" {
		return nil
	}

	// Validate ClusterRole is in the allowlist.
	if _, ok := allowedClusterRoles[role.ClusterRole]; !ok {
		return fmt.Errorf("capability %q: ClusterRole %q is not in the allowed list (only agenthive-sandbox is permitted)", cap.Name, role.ClusterRole)
	}

	rbName := "agent-sa-sandbox"
	rb := &rbacv1.RoleBinding{
		ObjectMeta: metav1.ObjectMeta{
			Name:      rbName,
			Namespace: capNS,
			Labels:    map[string]string{managedByLabel: managedByValue},
		},
		RoleRef: rbacv1.RoleRef{
			APIGroup: "rbac.authorization.k8s.io",
			Kind:     "ClusterRole",
			Name:     role.ClusterRole,
		},
		Subjects: []rbacv1.Subject{{
			Kind:      "ServiceAccount",
			Name:      agentServiceAccountName,
			Namespace: spec.Namespace,
		}},
	}

	if err := upsert(ctx, func() error {
		_, err := p.k8s.RbacV1().RoleBindings(capNS).Create(ctx, rb, metav1.CreateOptions{})
		return err
	}, func() error {
		_, err := p.k8s.RbacV1().RoleBindings(capNS).Update(ctx, rb, metav1.UpdateOptions{})
		return err
	}); err != nil {
		return fmt.Errorf("creating capability RoleBinding %s/%s: %w", capNS, rbName, err)
	}

	return nil
}

// teardownCapabilityRBAC removes the RoleBinding from the capability namespace.
func (p *Provisioner) teardownCapabilityRBAC(ctx context.Context, capNS string) error {
	if err := p.k8s.RbacV1().RoleBindings(capNS).Delete(ctx, "agent-sa-sandbox", metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
		return fmt.Errorf("removing capability RoleBinding %s: %w", capNS, err)
	}
	return nil
}
