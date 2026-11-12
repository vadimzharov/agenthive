// Command agenthive is AgentHive's control-plane app: a small HTTP server
// (REST API + static admin UI) that lets an admin deploy, edit, and delete
// coding-agent instances, each as its own Helm release of
// charts/agenthive-instance in its own Kubernetes namespace.
//
// See this repo's README for the overall architecture. Run via
// charts/agenthive in a real cluster; for local development against
// whatever cluster your kubeconfig points at:
//
//	go run ./cmd/agenthive
package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/vadimzharov/agenthive/internal/apiserver"
	"github.com/vadimzharov/agenthive/internal/credentials"
	"github.com/vadimzharov/agenthive/internal/helmutil"
	"github.com/vadimzharov/agenthive/internal/instances"
	"github.com/vadimzharov/agenthive/internal/k8sutil"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	addr := envOr("LISTEN_ADDR", ":8080")
	// web/ is a React+Vite app -- this must point at its *built* output
	// (web/dist after `cd web && npm install && npm run build`), not the
	// source tree, since there's no index.html to serve otherwise.
	webDir := envOr("WEB_DIR", "web/dist")
	// The namespace AgentHive's own ConfigMap-backed Store lives in --
	// NOT a namespace it manages instances inside of. Normally the
	// namespace AgentHive itself is deployed into (see
	// charts/agenthive/templates/deployment.yaml, which sets this from
	// the pod's own metadata.namespace via the downward API).
	storeNamespace := envOr("AGENTHIVE_NAMESPACE", "agenthive")

	restConfig, clientset, err := k8sutil.NewClientset()
	if err != nil {
		return err
	}

	installer, err := helmutil.New(restConfig)
	if err != nil {
		return err
	}

	store := instances.NewStore(clientset, storeNamespace)
	credsManager := credentials.NewManager(clientset, storeNamespace)
	agentSettings := instances.NewAgentSettingsStore(clientset, storeNamespace)
	provisioner := instances.NewProvisioner(clientset, restConfig, installer, store, credsManager, agentSettings, instances.DefaultConfig())

	srv := apiserver.New(provisioner, credsManager, agentSettings, webDir)
	httpServer := &http.Server{
		Addr:              addr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	// Created before any goroutine launch below so both the HTTP server
	// and the task watcher share the same shutdown signal.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	errCh := make(chan error, 1)
	go func() {
		log.Printf("AgentHive listening on %s (web dir: %s, store namespace: %s)", addr, webDir, storeNamespace)
		errCh <- httpServer.ListenAndServe()
	}()

	// AgentHive's first background loop -- see TaskWatcher's own doc
	// comment (internal/instances/taskwatcher.go) for why task mode is
	// the one thing here that needs one.
	taskWatcher := instances.NewTaskWatcher(clientset, store)
	go taskWatcher.Run(ctx)

	select {
	case err := <-errCh:
		if err != nil && err != http.ErrServerClosed {
			return err
		}
	case <-ctx.Done():
		log.Println("shutting down")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return httpServer.Shutdown(shutdownCtx)
	}
	return nil
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
