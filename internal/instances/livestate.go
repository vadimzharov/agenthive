package instances

import "k8s.io/client-go/kubernetes"

// LiveStateReader supplies the Kubernetes view used while assembling an
// instance list. Mutating and reconciliation code continues to use p.k8s.
// Client returns the read-only client surface so existing typed list/status
// helpers can share the same read path.
type LiveStateReader interface {
	Client() kubernetes.Interface
}

type directLiveStateReader struct{ client kubernetes.Interface }

func (r directLiveStateReader) Client() kubernetes.Interface { return r.client }
