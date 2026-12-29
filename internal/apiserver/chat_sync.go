package apiserver

import (
	"context"
	"errors"
	"time"

	"github.com/vadimzharov/agenthive/internal/actor"
	"github.com/vadimzharov/agenthive/internal/instances"
)

// ChatSyncRunnable reconciles known agent identities while this process holds
// the controller leader lease.
type ChatSyncRunnable struct{ Server *Server }

func (r ChatSyncRunnable) NeedLeaderElection() bool { return true }
func (r ChatSyncRunnable) Start(ctx context.Context) error {
	r.sync(ctx)
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
			r.sync(ctx)
		}
	}
}
func (r ChatSyncRunnable) sync(ctx context.Context) {
	s := r.Server
	if s == nil || s.chat == nil {
		return
	}
	state := s.restoreAPI()
	state.mu.Lock()
	restoring := state.uploading || state.applying
	state.mu.Unlock()
	if restoring {
		return
	}
	adminCtx := actor.WithRole(actor.With(ctx, "chat-sync"), "admin")
	list, err := s.provisioner.List(adminCtx)
	if err != nil {
		return
	}
	live := make(map[string]struct{}, len(list))
	for _, inst := range list {
		if inst == nil || inst.Spec.ID == "" {
			continue
		}
		live[inst.Spec.ID] = struct{}{}
		_ = s.chat.UpdateAgent(ctx, inst.Spec.ID, inst.Spec.Name, inst.Spec.Owner)
	}
	known, err := s.chat.Agents(ctx)
	if err != nil {
		return
	}
	for _, agent := range known {
		if _, ok := live[agent.ID]; ok {
			continue
		}
		_, getErr := s.provisioner.Get(adminCtx, agent.ID)
		if errors.Is(getErr, instances.ErrNotFound) {
			_ = s.chat.DeleteAgent(ctx, agent.ID)
		}
	}
}
