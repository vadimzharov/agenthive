package instances

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/chatapi"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// A chat run is one unattended run of a persistent agent for a conversation
// (#1365). It uses the task queue, but isn't a task: it has its own kind, no
// history, and its result is kept in an object of its own until the chat
// service has it.

// taskKindChat marks the request, the status record and the active task.
const taskKindChat = "chat"

// chatRunTitle is also in the wake check of the opencode definition, which
// leaves these sessions out.
const chatRunTitle = "Chat message"

// Reasons why StartChatRun can't start a run now. All are ErrTaskConflict.
var (
	ErrAgentStopped   = fmt.Errorf("%w: the agent is stopped", ErrTaskConflict)
	ErrAgentNotReady  = fmt.Errorf("%w: the agent is starting or restarting", ErrTaskConflict)
	ErrTaskQueueFull  = fmt.Errorf("%w: task queue is full", ErrTaskConflict)
	ErrChatNotAllowed = fmt.Errorf("%w: the agent can't be used for Chat", ErrTaskConflict)
)

// ChatRunState is where a chat run is on the cluster.
type ChatRunState string

const (
	// ChatRunUnknown: neither a request nor a result exists.
	ChatRunUnknown ChatRunState = ""
	ChatRunQueued  ChatRunState = "queued"
	ChatRunRunning ChatRunState = "running"
	// ChatRunEnded: its result waits for the chat service.
	ChatRunEnded ChatRunState = "ended"
)

// StoredChatRunResult is the result of a run the chat service doesn't have.
type StoredChatRunResult struct {
	AgentID string            `json:"agentId"`
	RunID   string            `json:"runId"`
	Result  chatapi.RunResult `json:"result"`
}

// ChatRunEvents receives a value after a chat run started or ended.
func (p *Provisioner) ChatRunEvents() <-chan struct{} { return p.chatRunSignal() }

func (p *Provisioner) chatRunSignal() chan struct{} {
	p.chatRunOnce.Do(func() { p.chatRunCh = make(chan struct{}, 1) })
	return p.chatRunCh
}

func (p *Provisioner) notifyChatRuns() {
	select {
	case p.chatRunSignal() <- struct{}{}:
	default:
	}
}

// StartChatRun puts a chat run into the agent's queue. sessionID is the
// session to continue; without one the run creates it. Starting a run that is
// queued, running, or ended with an unreported result has no effect.
func (p *Provisioner) StartChatRun(ctx context.Context, instanceID, runID, sessionID, text string, timeoutSeconds int) error {
	if !validTaskID(runID) || (sessionID != "" && !validTaskSessionID.MatchString(sessionID)) {
		return fmt.Errorf("%w: invalid chat run or session ID", ErrTaskInvalid)
	}
	state, err := p.ChatRunState(ctx, instanceID, runID)
	if err != nil || state != ChatRunUnknown {
		return err
	}
	cr, err := p.store.GetCR(ctx, instanceID)
	if err != nil {
		return err
	}
	spec, err := p.store.GetByID(ctx, instanceID)
	if err != nil {
		return err
	}
	if cr.Spec.Mode == "task" || !spec.hasChatCapability() {
		return ErrChatNotAllowed
	}
	if spec.Stopped {
		return ErrAgentStopped
	}
	if cr.Status.Phase != string(PhaseRunning) || cr.Status.WorkloadPhase != string(PhaseRunning) {
		return ErrAgentNotReady
	}
	if restart := p.computeRestartState(ctx, *spec); restart.RestartPending || restart.Restarting {
		return ErrAgentNotReady
	}
	req := TaskRequest{Instructions: text, TimeoutSeconds: timeoutSeconds, Workdir: "/workspace", Kind: taskKindChat, sessionID: sessionID, ContinueSession: sessionID != ""}
	session := taskSessionSpec(AgentType(cr.Spec.AgentType))
	if sessionID == "" && session != nil && session.Generate == "uuid" {
		if req.sessionID, err = newTaskSessionID(); err != nil {
			return err
		}
	}
	if session != nil && session.ResumeArgs != nil {
		// Round 2 is the reminder, see chatReminder.
		req.AutoContinue = &TaskAutoContinueRequest{MaxRounds: 2}
	}
	if _, err = p.store.createTaskRequest(ctx, instanceID, runID, req, ActorFrom(ctx)); err != nil {
		return err
	}
	return p.nudgeTasks(ctx, instanceID)
}

// chatReminderSeconds is how long the agent has to write a missing reply.
const chatReminderSeconds = 600

// chatRunEnv is what a chat run's environment has in addition: ah asks as this
// run and leaves a mark while a question is open. Without the variables of the
// terminal's session, it doesn't look for an open tab or wait in the
// background.
func chatRunEnv(id string, req TaskRequest) string {
	if req.Kind != taskKindChat {
		return ""
	}
	return "export AGENTHIVE_TASK_ID=" + shellQuote(id) + " AGENTHIVE_ASKED_FILE=" + shellQuote(taskPrivateDir(id)+"/asked") + "\nunset AGENTHIVE_SESSION_ENV AGENTHIVE_SESSION_WAIT\n"
}

// chatReminder asks once, in the same session, for a reply that is missing. An
// agent that shortened its session during a long run may have forgotten where
// its reply goes, and even the message.
func chatReminder(req TaskRequest) string {
	return "You ended this run without a task handoff, so your owner got no reply. If something is still missing, do it now, but don't repeat work that's done. Then write your complete reply to the handoff.\n\nThis is what the run was about:\n\n" + req.Instructions
}

func taskSessionSpec(agent AgentType) *v1alpha1.AgentTaskSessionSpec {
	definition := agentSpecFor(agent)
	if definition == nil || definition.Task == nil {
		return nil
	}
	return definition.Task.Session
}

// ChatRunState reports where a run is. A result is written before its request
// is deleted, so an existing run is never reported as unknown.
func (p *Provisioner) ChatRunState(ctx context.Context, agentID, runID string) (ChatRunState, error) {
	cm, err := p.store.client.CoreV1().ConfigMaps(p.store.namespace).Get(ctx, taskRequestName(agentID, runID), metav1.GetOptions{})
	if err == nil {
		req, decodeErr := decodeTaskRequest(cm)
		if decodeErr != nil || req.ID != runID || req.Request.Kind != taskKindChat {
			return ChatRunUnknown, nil
		}
		if cm.Annotations[taskPodUIDAnnotation] != "" {
			return ChatRunRunning, nil
		}
		return ChatRunQueued, nil
	}
	if !apierrors.IsNotFound(err) {
		return ChatRunUnknown, err
	}
	_, found, err := p.ChatRunResult(ctx, agentID, runID)
	if err != nil || !found {
		return ChatRunUnknown, err
	}
	return ChatRunEnded, nil
}

// CancelChatRun asks the controller to stop a queued or running chat run. The
// result follows like that of any other run. Tasks aren't found by it.
func (p *Provisioner) CancelChatRun(ctx context.Context, agentID, runID string) error {
	release, err := p.lockAgentTaskState(ctx, agentID)
	if err != nil {
		return err
	}
	defer release()
	configMaps := p.store.client.CoreV1().ConfigMaps(p.store.namespace)
	cm, err := configMaps.Get(ctx, taskRequestName(agentID, runID), metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return ErrTaskNotFound
	}
	if err != nil {
		return err
	}
	req, err := decodeTaskRequest(cm)
	if err != nil || req.Request.Kind != taskKindChat {
		return ErrTaskNotFound
	}
	if cm.Annotations == nil {
		cm.Annotations = map[string]string{}
	}
	cm.Labels[taskStateLabel] = "cancel-requested"
	cm.Annotations[taskCancelActorAnnotation] = ActorFrom(ctx)
	if _, err = configMaps.Update(ctx, cm, metav1.UpdateOptions{}); err != nil {
		return err
	}
	return p.nudgeTasks(ctx, agentID)
}

// saveEndedTask stores the end of a task or a chat run.
func (p *Provisioner) saveEndedTask(ctx context.Context, instanceID string, record TaskRecord, output string) error {
	if record.Kind != taskKindChat {
		return p.store.SaveTaskRecord(ctx, instanceID, record, output)
	}
	result := chatapi.RunResult{
		Outcome:   chatapi.RunSucceeded,
		SessionID: record.SessionID,
		Handoff:   truncateHead(strings.TrimSpace(record.HandoffBody), chatapi.MaxReplyBytes),
		Output:    truncateTail(strings.ToValidUTF8(output, "\uFFFD"), chatapi.MaxRunOutputBytes),
		StartedAt: record.StartedAt,
		EndedAt:   time.Now().UTC(),
	}
	if record.CompletedAt != nil {
		result.EndedAt = *record.CompletedAt
	}
	if record.Status != "Succeeded" {
		result.Outcome, result.Reason = chatRunFailure(record)
	}
	if err := p.store.SaveChatRunResult(ctx, instanceID, record.ID, result); err != nil {
		return err
	}
	if err := p.store.UpdateStatus(ctx, instanceID, func(st *v1alpha1.AgentInstanceStatus) {
		kept := make([]v1alpha1.AgentTaskRecord, 0, len(st.Tasks))
		for _, entry := range st.Tasks {
			if entry.ID != record.ID {
				kept = append(kept, entry)
			}
		}
		st.Tasks = kept
		setActiveTaskSummary(st)
	}); err != nil {
		return err
	}
	if err := p.store.client.CoreV1().ConfigMaps(p.store.namespace).Delete(ctx, taskRequestName(instanceID, record.ID), metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
		return err
	}
	p.notifyChatRuns()
	return nil
}

// chatRunFailure says how a run that didn't succeed ended, in a sentence for
// the owner. It never passes on an internal error text. The reasons it knows
// are those of the callers of cancelActiveTask and finishTask.
func chatRunFailure(record TaskRecord) (chatapi.RunOutcome, string) {
	reason := record.Reason
	if record.Status == "Cancelled" {
		switch {
		case strings.HasPrefix(reason, "cancelled: agent deleted"):
			return chatapi.RunFailed, "The agent was deleted."
		case strings.HasPrefix(reason, "cancelled: agent updated"):
			return chatapi.RunFailed, "The agent was edited during the run."
		case strings.HasPrefix(reason, "cancelled: agent restarted"), strings.HasPrefix(reason, "cancelled: agent process restarted"):
			return chatapi.RunFailed, "The agent was restarted during the run."
		case reason == "the agent was stopped":
			return chatapi.RunFailed, "The agent was stopped."
		case strings.HasPrefix(reason, "cancelled while queued"):
			return chatapi.RunCancelled, "You stopped it before the agent started."
		}
		return chatapi.RunCancelled, "You stopped it."
	}
	switch {
	case reason == "timed out":
		return chatapi.RunFailed, "The run reached its time limit."
	case reason == "the agent restarted during the task":
		return chatapi.RunFailed, "The agent restarted during the run."
	case reason == "task process disappeared":
		return chatapi.RunFailed, "The run ended unexpectedly."
	case reason == "queue full":
		return chatapi.RunFailed, "Too many tasks wait for this agent."
	case record.ExitCode != nil && *record.ExitCode != 125:
		return chatapi.RunFailed, fmt.Sprintf("The run failed with exit code %d.", *record.ExitCode)
	}
	return chatapi.RunFailed, "The run couldn't be started."
}

// truncateHead keeps the first limit bytes, ending at a whole character.
func truncateHead(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	for limit > 0 && !utf8.RuneStart(s[limit]) {
		limit--
	}
	return s[:limit]
}

// truncateTail keeps the last limit bytes, starting at a whole character.
func truncateTail(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	s = s[len(s)-limit:]
	for len(s) > 0 && !utf8.RuneStart(s[0]) {
		s = s[1:]
	}
	return s
}

// chatWorkdirScript prints the directory in which the agent's terminal starts:
// AGENT_WORKDIR when it exists, like agenthive-session.
const chatWorkdirScript = `d=${AGENT_WORKDIR:-/workspace}; [ -d "$d" ] || d=/workspace; realpath "$d"`

// chatSessionScript records the session of a chat run that ended before its
// runner did: stopped by the owner, out of time, or failed. Without it, the
// next message would start over and know nothing of the conversation. A
// generated ID only counts when the CLI has created the session, because
// continuing one that doesn't exist fails.
const chatSessionScript = `d=$1 id=$2 re=$3
[ ! -s "$d/session.id" ] || exit 0
if [ -n "$re" ]; then
  sed -n -E "s/.*$re.*/\\1/p" "$d/out.log" 2>/dev/null | head -n 1 > "$d/session.id"
  exit 0
fi
[ -n "$id" ] || exit 0
if [ "$(cat "$d/exit.code" 2>/dev/null)" != 0 ]; then
  found=$(find "$HOME" -maxdepth 7 \( -name node_modules -o -name .cache \) -prune -o -type f -size +0 -name "*$id*.jsonl" -print 2>/dev/null | head -n 1)
  [ -n "$found" ] || exit 0
fi
printf '%s\n' "$id" > "$d/session.id"
`

// recordChatSession runs chatSessionScript for a run that ended.
func (p *Provisioner) recordChatSession(ctx context.Context, instanceID string, record TaskRecord, target ShellTarget) error {
	cm, err := p.store.client.CoreV1().ConfigMaps(p.store.namespace).Get(ctx, taskRequestName(instanceID, record.ID), metav1.GetOptions{})
	if err != nil {
		return err
	}
	req, err := decodeTaskRequest(cm)
	if err != nil {
		return err
	}
	cr, err := p.store.GetCR(ctx, instanceID)
	if err != nil {
		return err
	}
	pattern := ""
	if session := taskSessionSpec(AgentType(cr.Spec.AgentType)); session != nil {
		pattern = strings.ReplaceAll(session.FromOutput, "/", `\/`)
	}
	_, err = p.runTaskExec(ctx, taskExecCheckTimeout, target, []string{"sh", "-c", chatSessionScript, "sh", taskPrivateDir(record.ID), req.SessionID, pattern}, nil)
	return err
}

func chatRunResultName(instanceID, runID string) string {
	return chatRunResultPrefix + instanceID + "-" + runID
}

// SaveChatRunResult keeps the result of a run. The first one counts.
func (s *Store) SaveChatRunResult(ctx context.Context, instanceID, runID string, result chatapi.RunResult) error {
	cr, err := s.GetCR(ctx, instanceID)
	if err != nil {
		return err
	}
	payload, err := json.Marshal(StoredChatRunResult{AgentID: instanceID, RunID: runID, Result: result})
	if err != nil {
		return err
	}
	cm := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: chatRunResultName(instanceID, runID), Namespace: s.namespace, Labels: map[string]string{managedByLabel: managedByValue, instanceIDLabel: instanceID, taskIDLabel: runID, chatRunResultLabel: "true"}, OwnerReferences: []metav1.OwnerReference{ownerRefTo(cr)}}, Data: map[string]string{taskKey: string(payload)}}
	if _, err = s.client.CoreV1().ConfigMaps(s.namespace).Create(ctx, cm, metav1.CreateOptions{}); apierrors.IsAlreadyExists(err) {
		return nil
	}
	return err
}

// ChatRunResult returns the result of a run the chat service doesn't have yet.
func (p *Provisioner) ChatRunResult(ctx context.Context, agentID, runID string) (chatapi.RunResult, bool, error) {
	cm, err := p.store.client.CoreV1().ConfigMaps(p.store.namespace).Get(ctx, chatRunResultName(agentID, runID), metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return chatapi.RunResult{}, false, nil
	}
	if err != nil {
		return chatapi.RunResult{}, false, err
	}
	var saved StoredChatRunResult
	if err := json.Unmarshal([]byte(cm.Data[taskKey]), &saved); err != nil {
		return chatapi.RunResult{}, false, errors.New("the stored chat run result can't be read")
	}
	return saved.Result, true, nil
}

// PendingChatRunResults lists the results the chat service doesn't have yet.
func (p *Provisioner) PendingChatRunResults(ctx context.Context) ([]StoredChatRunResult, error) {
	list, err := p.store.client.CoreV1().ConfigMaps(p.store.namespace).List(ctx, metav1.ListOptions{LabelSelector: managedByLabel + "=" + managedByValue + "," + chatRunResultLabel + "=true"})
	if err != nil {
		return nil, err
	}
	out := make([]StoredChatRunResult, 0, len(list.Items))
	for i := range list.Items {
		var result StoredChatRunResult
		if err := json.Unmarshal([]byte(list.Items[i].Data[taskKey]), &result); err != nil {
			// One damaged object must not hold back all other replies.
			log.Printf("chat runs: skipping unreadable result %s", list.Items[i].Name)
			continue
		}
		out = append(out, result)
	}
	return out, nil
}

// DeleteChatRunResult forgets a result the chat service has.
func (p *Provisioner) DeleteChatRunResult(ctx context.Context, agentID, runID string) error {
	err := p.store.client.CoreV1().ConfigMaps(p.store.namespace).Delete(ctx, chatRunResultName(agentID, runID), metav1.DeleteOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	}
	return err
}
