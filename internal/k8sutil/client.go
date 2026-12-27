// Package k8sutil builds the Kubernetes client AgentHive uses for
// everything that isn't a Helm action (namespaces, quotas, network
// policies, the ssh/env Secrets, and AgentHive's own desired-state
// store -- see internal/instances).
package k8sutil

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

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
		return tuned(cfg), nil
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
	return tuned(cfg), nil
}

// tuned raises client-go's default rate limit (QPS 5, burst 10) --
// controller-ish defaults from a different era that AgentHive actually
// hit in practice: the dashboard's polling plus any bursty handler
// (the browser proxy's cold start, a list of many instances) queued
// behind "client-side throttling" waits of a second and more. A measured
// 60-request instance list reached about 1.18 seconds at QPS 50; QPS 100
// and burst 300 cover a roughly 10-agent fleet with several polling tabs.
// Larger fleets still need list-result caching. These
// values are the common modern choice for a single control-plane
// client and still nowhere near what API Priority and Fairness would
// care about server-side.
func tuned(cfg *rest.Config) *rest.Config {
	cfg.QPS = 100
	cfg.Burst = 300
	// (issue #1330) Default request timeout so a single hanging API
	// request doesn't block a goroutine indefinitely. Watches and log
	// streams use their own context deadlines and are not affected by
	// this value.
	cfg.Timeout = 30 * time.Second
	return cfg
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
