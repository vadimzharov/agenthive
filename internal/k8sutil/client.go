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

// detectDeadConnections makes client-go notice a connection whose packets are
// dropped after 15 seconds. Its default (30 s idle, then 15 s for the ping) is
// longer than the leader election's 40-second renew deadline, so an outage of
// 30 seconds would cost AgentHive its lock. client-go reads these only from
// the environment; values set by the admin win.
func detectDeadConnections() {
	for name, seconds := range map[string]string{
		"HTTP2_READ_IDLE_TIMEOUT_SECONDS": "10",
		"HTTP2_PING_TIMEOUT_SECONDS":      "5",
	} {
		if os.Getenv(name) == "" {
			_ = os.Setenv(name, seconds)
		}
	}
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
	detectDeadConnections()
	cfg.QPS = 100
	cfg.Burst = 300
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
