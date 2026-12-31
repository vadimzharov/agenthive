package apiserver

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"sort"
	"sync"
	"time"

	v1alpha1 "github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/actor"
	"github.com/vadimzharov/agenthive/internal/chatapi"
	"github.com/vadimzharov/agenthive/internal/instances"
)

const (
	chatRunRetrySeconds = 15
	// chatRunUpkeep is how often results are reported without an event, and
	// how often the directory is compared.
	chatRunUpkeep = 15 * time.Second
	// chatRunAudit is how often accepted runs are compared with the cluster,
	// and how often an unchanged directory is sent anyway: the chat service
	// may have been restored.
	chatRunAudit = time.Minute
	// chatRunLostAfter is how long an accepted run may be missing.
	chatRunLostAfter = 2 * time.Minute
	chatRunLost      = "The run was lost, probably because AgentHive was restored or restarted."
	chatAgentGone    = "The agent was deleted."
	chatAgentStopped = "The agent is stopped."
)

// chatRuns is AgentHive's side of the runs of conversations. Only the leader
// runs it.
type chatRuns struct {
	service     chatapi.ConversationService
	provisioner *instances.Provisioner
	teamLookup  AgentTeamLookup
	paused      func() bool
	// directory is what the chat service was sent last, and when.
	directory   string
	directoryAt time.Time
}

// RunChatRuns starts the runs of conversations and reports their results,
// until ctx ends.
func (s *Server) RunChatRuns(ctx context.Context) {
	if s.conversations == nil {
		return
	}
	c := &chatRuns{service: s.conversations, provisioner: s.provisioner, teamLookup: s.teamLookup, paused: func() bool { return chatSyncPaused(s.restoreAPI()) }}
	ctx = actor.WithRole(actor.With(ctx, "chat"), "admin")
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		c.upkeep(ctx)
	}()
	c.deliver(ctx)
	wg.Wait()
}

func chatSleep(ctx context.Context, d time.Duration) {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
	case <-timer.C:
	}
}

// deliver waits for runs and starts them.
func (c *chatRuns) deliver(ctx context.Context) {
	backoff := time.Second
	logged := false
	for ctx.Err() == nil {
		if c.paused() {
			chatSleep(ctx, time.Second)
			continue
		}
		runs, err := c.service.Runs(ctx, chatapi.MaxWait)
		if err != nil {
			if ctx.Err() == nil && !logged {
				log.Printf("chat runs: the chat service is unavailable; retrying with backoff")
				logged = true
			}
			chatSleep(ctx, backoff)
			backoff = min(2*backoff, 30*time.Second)
			continue
		}
		backoff, logged = time.Second, false
		for _, run := range runs {
			// A run that isn't reported is handed out again.
			if ctx.Err() != nil || c.paused() {
				break
			}
			c.start(ctx, run)
		}
	}
}

func (c *chatRuns) start(ctx context.Context, run chatapi.Run) {
	update := c.tryStart(ctx, run)
	if err := c.service.UpdateRun(ctx, run.ID, update); err != nil && !errors.Is(err, chatapi.ErrRunNotFound) {
		log.Printf("chat runs: state of run %s not reported: %v", run.ID, err)
		return
	}
	if update.State != chatapi.RunAccepted {
		return
	}
	// The owner may have stopped the run or deleted the conversation while
	// it was being started.
	info, _, _, err := c.service.GetRun(ctx, run.ID)
	if errors.Is(err, chatapi.ErrRunNotFound) || (err == nil && info.EndedAt != nil) {
		if err := c.provisioner.CancelChatRun(ctx, run.AgentID, run.ID); err != nil && !errors.Is(err, instances.ErrTaskNotFound) {
			log.Printf("chat runs: run %s not cancelled: %v", run.ID, err)
		}
	}
}

// tryStart starts a run if the agent can take it now, and returns what to
// report.
func (c *chatRuns) tryStart(ctx context.Context, run chatapi.Run) chatapi.RunUpdate {
	reject := func(detail string) chatapi.RunUpdate {
		return chatapi.RunUpdate{State: chatapi.RunRejected, Detail: detail}
	}
	retry := func(detail string) chatapi.RunUpdate {
		return chatapi.RunUpdate{State: chatapi.RunRetry, Detail: detail, RetryAfterSeconds: chatRunRetrySeconds}
	}
	spec, err := c.provisioner.GetStoredSpecByID(ctx, run.AgentID)
	switch {
	case errors.Is(err, instances.ErrNotFound):
		return reject(chatAgentGone)
	case err != nil:
		return retry("AgentHive couldn't check the agent.")
	case instances.EffectiveOwner(spec.Owner) != instances.EffectiveOwner(run.Owner):
		return reject("The agent has another owner now.")
	case spec.Mode == "task" || !instances.CapabilityMapEnables(spec.Capabilities, "chat"):
		return reject("The agent doesn't have the Chat capability.")
	}
	teamContext, teamDecision := c.teamContext(ctx, run)
	if teamDecision != nil {
		return *teamDecision
	}
	run.Team = teamContext
	err = c.provisioner.StartChatRun(ctx, run.AgentID, run.ID, run.SessionID, instances.ChatRunInstructions(run), run.TimeoutSeconds)
	switch {
	case err == nil:
		return chatapi.RunUpdate{State: chatapi.RunAccepted}
	case errors.Is(err, instances.ErrAgentStopped):
		return reject(chatAgentStopped)
	case errors.Is(err, instances.ErrNotFound):
		return reject(chatAgentGone)
	case errors.Is(err, instances.ErrTaskQueueFull):
		return retry("Too many tasks wait for this agent.")
	case errors.Is(err, instances.ErrAgentNotReady):
		if time.Since(run.FirstTriedAt) > chatapi.MaxRestartWait {
			return reject("The agent didn't become ready in time.")
		}
		return retry("The agent is starting or restarting.")
	case errors.Is(err, instances.ErrTaskConflict), errors.Is(err, instances.ErrTaskInvalid):
		log.Printf("chat runs: run %s can't start: %v", run.ID, err)
		return reject("The run couldn't be started.")
	}
	log.Printf("chat runs: run %s not started: %v", run.ID, err)
	return retry("AgentHive couldn't start the run.")
}

// teamContext attaches the owner's current team description before every run.
// For teammate conversations it also enforces membership again after dequeue.
func (c *chatRuns) teamContext(ctx context.Context, run chatapi.Run) (*chatapi.TeamContext, *chatapi.RunUpdate) {
	reject := func(detail string) *chatapi.RunUpdate {
		return &chatapi.RunUpdate{State: chatapi.RunRejected, Detail: detail}
	}
	retry := func() *chatapi.RunUpdate {
		return &chatapi.RunUpdate{State: chatapi.RunRetry, Detail: "AgentHive couldn't check the team.", RetryAfterSeconds: chatRunRetrySeconds}
	}
	if c.teamLookup == nil {
		if run.Between != nil {
			return nil, retry()
		}
		return nil, nil
	}
	team, err := c.teamLookup.ForAgent(ctx, run.AgentID)
	if err != nil {
		if isAgentNotInTeam(err) {
			if run.Between != nil {
				return nil, reject("The agents aren't in the same team anymore.")
			}
			return nil, nil
		}
		if run.Between == nil {
			return nil, nil
		}
		return nil, retry()
	}
	if team == nil {
		if run.Between != nil {
			return nil, reject("The agents aren't in the same team anymore.")
		}
		return nil, nil
	}
	if instances.EffectiveOwner(team.Spec.Owner) != instances.EffectiveOwner(run.Owner) {
		if run.Between != nil {
			return nil, reject("The agents aren't in the same team anymore.")
		}
		return nil, nil
	}
	members := make(map[string]v1alpha1.TeamAgent, len(team.Spec.Agents))
	for _, member := range team.Spec.Agents {
		members[member.AgentID] = member
	}
	own, inTeam := members[run.AgentID]
	if !inTeam {
		if run.Between != nil {
			return nil, reject("The agents aren't in the same team anymore.")
		}
		return nil, nil
	}
	if run.Between != nil {
		from, fromOK := members[run.Between.From.AgentID]
		to, toOK := members[run.Between.To.AgentID]
		if !fromOK || !toOK || run.Between.TeamID != agentTeamID(team) || from.AgentID == to.AgentID {
			return nil, reject("The agents aren't in the same team anymore.")
		}
	}
	context := &chatapi.TeamContext{TeamName: team.Spec.Name, OwnRole: own.Role, OwnDescription: own.Description}
	for _, member := range team.Spec.Agents {
		if member.AgentID == run.AgentID {
			continue
		}
		other, err := c.provisioner.GetStoredSpecByID(ctx, member.AgentID)
		if err != nil {
			if errors.Is(err, instances.ErrNotFound) {
				continue
			}
			if run.Between == nil {
				return nil, nil
			}
			return nil, retry()
		}
		status := "running"
		if other.Stopped {
			status = "stopped"
		}
		context.Peers = append(context.Peers, chatapi.TeamContextPeer{Role: member.Role, Name: other.Name, Type: string(other.AgentType), Status: status, Description: member.Description})
	}
	return context, nil
}

// upkeep reports starts and results, and keeps the directory current.
func (c *chatRuns) upkeep(ctx context.Context) {
	ticker := time.NewTicker(chatRunUpkeep)
	defer ticker.Stop()
	var listed time.Time
	for ctx.Err() == nil {
		if !c.paused() {
			c.reportResults(ctx)
			// An event or a tick: a run may have started.
			c.checkActive(ctx)
			if time.Since(listed) >= chatRunUpkeep-time.Second {
				c.syncDirectory(ctx)
				listed = time.Now()
			}
		}
		select {
		case <-ctx.Done():
		case <-ticker.C:
		case <-c.provisioner.ChatRunEvents():
		}
	}
}

func (c *chatRuns) reportResults(ctx context.Context) {
	results, err := c.provisioner.PendingChatRunResults(ctx)
	if err != nil {
		if ctx.Err() == nil {
			log.Printf("chat runs: results not listed: %v", err)
		}
		return
	}
	for _, pending := range results {
		err := c.service.FinishRun(ctx, pending.RunID, pending.Result)
		// The conversation was deleted, or the result can never be stored:
		// trying again changes nothing.
		if errors.Is(err, chatapi.ErrInvalid) {
			log.Printf("chat runs: the chat service refused the result of run %s", pending.RunID)
			err = c.service.FinishRun(ctx, pending.RunID, chatapi.RunResult{Outcome: chatapi.RunFailed, Reason: "The reply couldn't be stored.", EndedAt: pending.Result.EndedAt})
		}
		if err != nil && !errors.Is(err, chatapi.ErrRunNotFound) {
			continue
		}
		if err := c.provisioner.DeleteChatRunResult(ctx, pending.AgentID, pending.RunID); err != nil {
			log.Printf("chat runs: result of run %s not deleted: %v", pending.RunID, err)
		}
	}
}

// checkActive compares the runs the chat service waits for with the cluster.
func (c *chatRuns) checkActive(ctx context.Context) {
	active, err := c.service.ActiveRuns(ctx)
	if err != nil {
		return
	}
	for _, run := range active {
		state, err := c.provisioner.ChatRunState(ctx, run.AgentID, run.ID)
		if err != nil {
			continue
		}
		reason := ""
		switch state {
		case instances.ChatRunRunning:
			_ = c.service.UpdateRun(ctx, run.ID, chatapi.RunUpdate{State: chatapi.RunStarted})
		case instances.ChatRunUnknown:
			if _, err := c.provisioner.GetStoredSpecByID(ctx, run.AgentID); errors.Is(err, instances.ErrNotFound) {
				reason = chatAgentGone
			} else if time.Since(run.AcceptedAt) > chatRunLostAfter {
				reason = chatRunLost
			}
		}
		if reason != "" {
			_ = c.service.FinishRun(ctx, run.ID, chatapi.RunResult{Outcome: chatapi.RunFailed, Reason: reason, EndedAt: time.Now().UTC()})
		}
	}
}

func (c *chatRuns) syncDirectory(ctx context.Context) {
	list, err := c.provisioner.List(ctx)
	if err != nil {
		return
	}
	agents := make([]chatapi.DirectoryAgent, 0, len(list))
	for _, agent := range list {
		if agent == nil || agent.Spec.ID == "" || agent.Spec.Mode == "task" || !instances.CapabilityMapEnables(agent.Spec.Capabilities, "chat") {
			continue
		}
		state := chatDirectoryState(agent)
		agents = append(agents, chatapi.DirectoryAgent{ID: agent.Spec.ID, Name: agent.Spec.Name, Owner: instances.EffectiveOwner(agent.Spec.Owner), State: state})
	}
	sort.Slice(agents, func(i, j int) bool { return agents[i].ID < agents[j].ID })
	encoded, err := json.Marshal(agents)
	if err != nil {
		return
	}
	if string(encoded) == c.directory && time.Since(c.directoryAt) < chatRunAudit {
		return
	}
	if err := c.service.PutDirectory(ctx, agents); err == nil {
		c.directory, c.directoryAt = string(encoded), time.Now()
	}
}

func chatDirectoryState(agent *instances.Instance) chatapi.DirectoryState {
	if agent.Spec.Stopped {
		return chatapi.DirectoryStopped
	}
	if agent.Spec.Provisioning || agent.Phase != instances.PhaseRunning {
		return chatapi.DirectoryStarting
	}
	if agent.ActiveTask != nil {
		return chatapi.DirectoryBusy
	}
	return chatapi.DirectoryRunning
}
