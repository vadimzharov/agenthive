package apiserver

import (
	"context"
	"errors"
	"time"

	"github.com/vadimzharov/agenthive/internal/actor"
	"github.com/vadimzharov/agenthive/internal/chatapi"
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
	if chatSyncPaused(s.restoreAPI()) {
		return
	}
	adminCtx := actor.WithRole(actor.With(ctx, "chat-sync"), "admin")
	known, err := s.chat.Agents(ctx)
	if err != nil {
		return
	}
	list, err := s.provisioner.List(adminCtx)
	if err != nil {
		return
	}
	current := make([]chatapi.Agent, 0, len(list))
	for _, inst := range list {
		if inst != nil && inst.Spec.ID != "" {
			current = append(current, chatapi.Agent{ID: inst.Spec.ID, Name: inst.Spec.Name, Owner: inst.Spec.Owner})
		}
	}
	reconcileChatAgents(ctx, s.chat, known, current, nil, func(id string) error { _, e := s.provisioner.Get(adminCtx, id); return e })
}

func reconcileChatAgents(ctx context.Context, service chatapi.Service, known, current []chatapi.Agent, listErr error, get func(string) error) {
	if listErr != nil {
		return
	}
	knownByID := make(map[string]chatapi.Agent, len(known))
	for _, agent := range known {
		knownByID[agent.ID] = agent
	}
	live := make(map[string]struct{}, len(current))
	for _, agent := range current {
		live[agent.ID] = struct{}{}
		// An agent the service doesn't know has never asked anything.
		if old, ok := knownByID[agent.ID]; ok && (old.Name != agent.Name || old.Owner != agent.Owner) {
			_ = service.UpdateAgent(ctx, agent.ID, agent.Name, agent.Owner)
		}
	}
	for _, agent := range known {
		if _, ok := live[agent.ID]; ok {
			continue
		}
		if errors.Is(get(agent.ID), instances.ErrNotFound) {
			_ = service.DeleteAgent(ctx, agent.ID)
		}
	}
}

func chatSyncPaused(state *restoreAPIState) bool {
	if state == nil {
		return false
	}
	state.mu.Lock()
	defer state.mu.Unlock()
	return state.uploading || state.applying
}
