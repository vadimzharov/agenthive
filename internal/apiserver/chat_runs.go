package apiserver

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"time"

	"github.com/vadimzharov/agenthive/internal/actor"
	"github.com/vadimzharov/agenthive/internal/chatapi"
	"github.com/vadimzharov/agenthive/internal/instances"
)

const chatRunRetrySeconds = 15

// RunChatRuns runs the leader-only conversation delivery and recovery loop.
func (s *Server) RunChatRuns(ctx context.Context) {
	ticker := time.NewTicker(chatRunRetrySeconds * time.Second)
	defer ticker.Stop()
	lastAudit := time.Time{}
	for {
		if s.conversations != nil && !chatSyncPaused(s.restoreAPI()) {
			s.syncChatDirectory(ctx)
			s.startChatRuns(ctx)
			s.reportChatRunResults(ctx)
			if lastAudit.IsZero() || time.Since(lastAudit) >= time.Minute {
				s.reconcileChatRuns(ctx)
				lastAudit = time.Now()
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (s *Server) reportChatRunResults(ctx context.Context) {
	results, err := s.provisioner.PendingChatRunResults(ctx)
	if err != nil {
		return
	}
	for _, pending := range results {
		if err := s.conversations.FinishRun(ctx, pending.RunID, pending.Result); err != nil {
			continue
		}
		_ = s.provisioner.DeleteChatRunResult(ctx, pending.AgentID, pending.RunID)
	}
}

func (s *Server) startChatRuns(ctx context.Context) {
	runs, err := s.conversations.Runs(ctx, time.Second)
	if err != nil {
		return
	}
	adminCtx := actor.WithRole(actor.With(ctx, "chat-runs"), "admin")
	for _, run := range runs {
		instance, getErr := s.provisioner.GetByID(adminCtx, run.AgentID)
		if errors.Is(getErr, instances.ErrNotFound) || (getErr == nil && (instances.EffectiveOwner(instance.Spec.Owner) != instances.EffectiveOwner(run.Owner) || instance.Spec.Mode == "task" || !instances.CapabilityMapEnables(instance.Spec.Capabilities, "chat"))) {
			_ = s.conversations.UpdateRun(ctx, run.ID, chatapi.RunUpdate{State: chatapi.RunRejected, Detail: "The agent is no longer available for Chat."})
			continue
		}
		if getErr != nil {
			_ = s.conversations.UpdateRun(ctx, run.ID, chatapi.RunUpdate{State: chatapi.RunRetry, RetryAfterSeconds: chatRunRetrySeconds})
			continue
		}
		if instance.Spec.Stopped {
			_ = s.conversations.UpdateRun(ctx, run.ID, chatapi.RunUpdate{State: chatapi.RunRejected, Detail: "The agent is stopped."})
			continue
		}
		if instance.Spec.Provisioning || instance.Phase != instances.PhaseRunning || instance.Spec.WorkloadPhase != string(instances.PhaseRunning) {
			if time.Since(run.FirstTriedAt) > chatapi.MaxRestartWait {
				_ = s.conversations.UpdateRun(ctx, run.ID, chatapi.RunUpdate{State: chatapi.RunRejected, Detail: "The agent did not become ready in time."})
			} else {
				_ = s.conversations.UpdateRun(ctx, run.ID, chatapi.RunUpdate{State: chatapi.RunRetry, RetryAfterSeconds: chatRunRetrySeconds})
			}
			continue
		}
		text := instances.ChatRunInstructions(run)
		_, startErr := s.provisioner.StartChatRun(adminCtx, run.AgentID, run.ID, run.SessionID, text, run.TimeoutSeconds)
		if startErr != nil {
			if strings.Contains(startErr.Error(), "stopped") {
				_ = s.conversations.UpdateRun(ctx, run.ID, chatapi.RunUpdate{State: chatapi.RunRejected, Detail: "The agent is stopped."})
			} else if strings.Contains(startErr.Error(), "queue is full") || strings.Contains(startErr.Error(), "not Running") || strings.Contains(startErr.Error(), "restarting") {
				if time.Since(run.FirstTriedAt) > chatapi.MaxRestartWait && !strings.Contains(startErr.Error(), "queue is full") {
					_ = s.conversations.UpdateRun(ctx, run.ID, chatapi.RunUpdate{State: chatapi.RunRejected, Detail: "The agent did not become ready in time."})
				} else {
					_ = s.conversations.UpdateRun(ctx, run.ID, chatapi.RunUpdate{State: chatapi.RunRetry, RetryAfterSeconds: chatRunRetrySeconds})
				}
			} else {
				_ = s.conversations.UpdateRun(ctx, run.ID, chatapi.RunUpdate{State: chatapi.RunRejected, Detail: "The run could not be started."})
			}
			continue
		}
		_ = s.conversations.UpdateRun(ctx, run.ID, chatapi.RunUpdate{State: chatapi.RunAccepted})
	}
}

func (s *Server) syncChatDirectory(ctx context.Context) {
	adminCtx := actor.WithRole(actor.With(ctx, "chat-runs"), "admin")
	list, err := s.provisioner.List(adminCtx)
	if err != nil {
		return
	}
	directory := make([]chatapi.DirectoryAgent, 0, len(list))
	for _, agent := range list {
		if agent == nil || agent.Spec.ID == "" || instances.EffectiveOwner(agent.Spec.Owner) == "none:" || agent.Spec.Mode == "task" || !instances.CapabilityMapEnables(agent.Spec.Capabilities, "chat") {
			continue
		}
		state := chatapi.DirectoryRunning
		switch {
		case agent.Spec.Stopped:
			state = chatapi.DirectoryStopped
		case agent.Spec.Provisioning || agent.Phase != instances.PhaseRunning || agent.Spec.WorkloadPhase != string(instances.PhaseRunning):
			state = chatapi.DirectoryStarting
		case agent.ActiveTask != nil:
			state = chatapi.DirectoryBusy
		}
		directory = append(directory, chatapi.DirectoryAgent{ID: agent.Spec.ID, Name: agent.Spec.Name, Owner: agent.Spec.Owner, State: state})
	}
	sort.Slice(directory, func(i, j int) bool { return directory[i].ID < directory[j].ID })
	encoded, err := json.Marshal(directory)
	if err != nil {
		return
	}
	s.chatDirectoryMu.Lock()
	defer s.chatDirectoryMu.Unlock()
	if string(encoded) == s.chatDirectoryJSON {
		return
	}
	if err := s.conversations.PutDirectory(ctx, directory); err == nil {
		s.chatDirectoryJSON = string(encoded)
	}
}

func (s *Server) reconcileChatRuns(ctx context.Context) {
	active, err := s.conversations.ActiveRuns(ctx)
	if err != nil {
		return
	}
	for _, run := range active {
		exists, started, stateErr := s.provisioner.ChatRunState(ctx, run.AgentID, run.ID)
		if stateErr != nil || exists {
			if stateErr == nil && started {
				_ = s.conversations.UpdateRun(ctx, run.ID, chatapi.RunUpdate{State: chatapi.RunStarted})
			}
			continue
		}
		if time.Since(run.AcceptedAt) <= 2*time.Minute {
			continue
		}
		now := time.Now().UTC()
		_ = s.conversations.FinishRun(ctx, run.ID, chatapi.RunResult{Outcome: chatapi.RunFailed, Reason: "The run was lost, probably because AgentHive was restored or restarted.", EndedAt: now})
	}
}
