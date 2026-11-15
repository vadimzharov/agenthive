package instances

import (
	"context"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// supplementalGroupsPolicyStrictSupported reports whether every node in
// the cluster advertises support for the pod-level
// securityContext.supplementalGroupsPolicy field
// (.status.features.supplementalGroupsPolicy, set by the kubelet when
// both it and the container runtime implement it).
//
// The browser capability needs that policy set to Strict on containerd
// 2.2+ (issue #35): jlesage/chromium ships /etc/passwd and /etc/group as
// absolute symlinks into /tmp, and containerd's rooted lookup of the
// image's groups refuses to follow them ("openat etc/passwd: path
// escapes from parent"), failing container creation outright. Strict
// skips that lookup. But a kubelet that doesn't support the field
// *rejects* any pod requesting it, so it can only be set when every node
// the pod might land on supports it -- which is why this is all-or-
// nothing across nodes rather than a scheduling constraint.
//
// Returns false on any error (e.g. an older AgentHive ClusterRole without
// nodes get/list) -- falling back to not setting the policy, which is the
// pre-#35 behavior and still works on runtimes older than containerd 2.2.
func (p *Provisioner) supplementalGroupsPolicyStrictSupported(ctx context.Context) (bool, error) {
	nodes, err := p.k8s.CoreV1().Nodes().List(ctx, metav1.ListOptions{})
	if err != nil {
		return false, err
	}
	if len(nodes.Items) == 0 {
		return false, nil
	}
	for _, n := range nodes.Items {
		f := n.Status.Features
		if f == nil || f.SupplementalGroupsPolicy == nil || !*f.SupplementalGroupsPolicy {
			return false, nil
		}
	}
	return true, nil
}
