// Package k8sutil builds the Kubernetes client AgentHive uses for
// everything that isn't a Helm action (namespaces, quotas, network
// policies, the ssh/env Secrets, and AgentHive's own desired-state
// store -- see internal/instances).
package k8sutil

import (
	"fmt"
	"os"
	"path/filepath"

	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
)

// NewConfig resolves the Kubernetes API config: in-cluster when running as
// a pod (the normal case -- see charts/agenthive's ServiceAccount),
// falling back to $KUBECONFIG / ~/.kube/config for running `go run
// ./cmd/agenthive` from a workstation against a dev cluster.
func NewConfig() (*rest.Config, error) {
	if cfg, err := rest.InClusterConfig(); err == nil {
		return cfg, nil
	}

	kubeconfig := os.Getenv("KUBECONFIG")
	if kubeconfig == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, fmt.Errorf("not running in-cluster and no $HOME to find a default kubeconfig: %w", err)
		}
		kubeconfig = filepath.Join(home, ".kube", "config")
	}

	cfg, err := clientcmd.BuildConfigFromFlags("", kubeconfig)
	if err != nil {
		return nil, fmt.Errorf("loading kubeconfig %s (not running in-cluster either): %w", kubeconfig, err)
	}
	return cfg, nil
}

// NewClientset wraps NewConfig with the typed clientset constructor, the
// combination most callers actually want.
func NewClientset() (*rest.Config, kubernetes.Interface, error) {
	cfg, err := NewConfig()
	if err != nil {
		return nil, nil, err
	}
	cs, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		return nil, nil, fmt.Errorf("building clientset: %w", err)
	}
	return cfg, cs, nil
}
