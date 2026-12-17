package main

import (
	"context"
	"log"

	"github.com/vadimzharov/agenthive/internal/backup/restore"
	"k8s.io/client-go/kubernetes"
)

// restoreBlocks reports whether a restore from a backup pauses what, and
// logs it. A state that can't be read counts as blocking: deleting agents
// is the one thing that can't be undone.
func restoreBlocks(ctx context.Context, kube kubernetes.Interface, namespace, what string) bool {
	active, reason, err := restore.Active(ctx, kube, namespace)
	if err != nil {
		log.Printf("restore: %s paused: %v", what, err)
		return true
	}
	if active {
		log.Printf("restore: %s paused: %s", what, reason)
	}
	return active
}
