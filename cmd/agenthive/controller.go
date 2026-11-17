package main

import (
	"fmt"
	"log"

	"github.com/go-logr/logr/funcr"
	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
)

// newControllerManager builds the controller-runtime manager for the
// AgentInstance controller: watches only AgentHive's own namespace,
// leader-elected through a Lease there, no metrics or probe listeners.
func newControllerManager(restConfig *rest.Config, namespace string) (ctrl.Manager, error) {
	ctrl.SetLogger(funcr.New(func(prefix, args string) {
		log.Printf("controller-runtime: %s %s", prefix, args)
	}, funcr.Options{Verbosity: 0}))

	scheme := runtime.NewScheme()
	if err := clientgoscheme.AddToScheme(scheme); err != nil {
		return nil, err
	}
	if err := v1alpha1.AddToScheme(scheme); err != nil {
		return nil, err
	}
	mgr, err := ctrl.NewManager(restConfig, ctrl.Options{
		Scheme:                        scheme,
		Metrics:                       metricsserver.Options{BindAddress: "0"},
		HealthProbeBindAddress:        "0",
		LeaderElection:                true,
		LeaderElectionID:              "agenthive-controller",
		LeaderElectionNamespace:       namespace,
		LeaderElectionReleaseOnCancel: true,
		Cache:                         cache.Options{DefaultNamespaces: map[string]cache.Config{namespace: {}}},
	})
	if err != nil {
		return nil, fmt.Errorf("creating the controller manager: %w", err)
	}
	return mgr, nil
}
