package apiserver

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/chatapi"
	"github.com/vadimzharov/agenthive/internal/instances"
	utilsexec "k8s.io/client-go/util/exec"
)

const chatWakeExecTimeout = 15 * time.Second

var validWakeEnvName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,127}$`)

func wakePending(detail string) chatapi.DeliveryResult {
	return chatapi.DeliveryResult{State: chatapi.DeliveryPending, Detail: detail, RetryAfterSeconds: 30}
}

func wakePendingAfter(detail string, seconds int) chatapi.DeliveryResult {
	return chatapi.DeliveryResult{State: chatapi.DeliveryPending, Detail: detail, RetryAfterSeconds: seconds}
}

func wakeFailed(detail string) chatapi.DeliveryResult {
	return chatapi.DeliveryResult{State: chatapi.DeliveryFailed, Detail: detail}
}

func wakeAdvice(id int64) string {
	return fmt.Sprintf("This agent can't be woken. Tell it in your terminal: ah answer %d", id)
}

// DeliverChatAnswer implements the instance delivery policy used by the
// leader-only chat delivery loop. Answer text is passed only over stdin to a
// private file; commands receive its path through the environment.
func (s *Server) DeliverChatAnswer(ctx context.Context, q chatapi.Question) chatapi.DeliveryResult {
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	spec, err := s.provisioner.GetStoredSpecByID(ctx, q.AgentID)
	if errors.Is(err, instances.ErrNotFound) {
		return wakeFailed("The agent no longer exists.")
	}
	if err != nil {
		return wakePending("Couldn't check whether the agent is ready.")
	}
	if q.Origin.TaskID != "" {
		return s.continueTaskWithAnswer(ctx, q)
	}
	if spec.Stopped {
		return wakePending("The agent is stopped.")
	}
	target, err := s.provisioner.ResolveShellTargetByID(ctx, spec.ID)
	if errors.Is(err, instances.ErrPodNotRunning) {
		return wakePending("The agent is starting or restarting.")
	}
	if err != nil {
		if errors.Is(err, instances.ErrNotFound) {
			return wakeFailed("The agent no longer exists.")
		}
		return wakePending("Couldn't check whether the agent is ready.")
	}
	if q.Origin.SessionID == "" || !instances.ValidWakeSessionID(q.Origin.SessionID) {
		return wakeFailed(wakeAdvice(q.ID))
	}
	definition, err := s.provisioner.AgentDefinitionSpec(ctx, spec.AgentType)
	if err != nil || definition.Interactive == nil || definition.Interactive.Wake == nil {
		return wakeFailed(wakeAdvice(q.ID))
	}
	wake := definition.Interactive.Wake
	if !validWakeEnvName.MatchString(wake.SessionEnv) {
		return wakeFailed(wakeAdvice(q.ID))
	}
	message := instances.ChatWakeMessage(q)
	messageFile, err := s.writeWakeMessage(ctx, target, q.ID, message)
	if err != nil {
		return wakePending("Couldn't stage the answer for delivery.")
	}
	result := s.deliverWakeCommand(ctx, target, q.AgentID, q.ID, q.Origin.SessionID, wake, messageFile)
	_ = s.removeWakeMessage(ctx, target, messageFile)
	return result
}

type chatTaskContinuation interface {
	TaskRecord(context.Context, string, string) (instances.TaskRecord, error)
	StartTask(context.Context, string, instances.TaskRequest) (instances.TaskRecord, error)
}

func (s *Server) continueTaskWithAnswer(ctx context.Context, q chatapi.Question) chatapi.DeliveryResult {
	return continueChatTaskWithAnswer(ctx, s.provisioner, q)
}

func continueChatTaskWithAnswer(ctx context.Context, tasks chatTaskContinuation, q chatapi.Question) chatapi.DeliveryResult {
	record, err := tasks.TaskRecord(ctx, q.AgentID, q.Origin.TaskID)
	if err != nil {
		if errors.Is(err, instances.ErrNotFound) || errors.Is(err, instances.ErrTaskNotFound) {
			return wakeFailed("The task session no longer exists.")
		}
		return wakePending("The task session isn't ready to continue.")
	}
	if record.Status == "Running" || record.Status == "Queued" {
		return wakePending("The task is still running.")
	}
	_, err = tasks.StartTask(ctx, q.AgentID, instances.TaskRequest{Instructions: instances.ChatWakeMessage(q), ContinueTask: q.Origin.TaskID})
	if err != nil {
		if errors.Is(err, instances.ErrNotFound) || errors.Is(err, instances.ErrTaskNotFound) {
			return wakeFailed("The task session no longer exists.")
		}
		if errors.Is(err, instances.ErrTaskConflict) && !strings.Contains(err.Error(), "agent is stopped") && !strings.Contains(err.Error(), "agent is not Running") && !strings.Contains(err.Error(), "agent is restarting") {
			return wakeFailed("The task session can't be continued: " + err.Error())
		}
		return wakePending("The task session couldn't be continued yet.")
	}
	return chatapi.DeliveryResult{State: chatapi.DeliveryDelivered}
}

func (s *Server) writeWakeMessage(ctx context.Context, target instances.ShellTarget, questionID int64, message string) (string, error) {
	if questionID < 1 {
		return "", errors.New("invalid question id")
	}
	file := "/tmp/agenthive-wake-" + strconv.FormatInt(questionID, 10)
	command := []string{"/bin/sh", "-c", "umask 077; mkdir -p /tmp; cat > \"$1\"", "agenthive-wake", file}
	ctx, cancel := context.WithTimeout(ctx, chatWakeExecTimeout)
	defer cancel()
	if err := s.provisioner.ExecCommandAgentByIDInput(ctx, target, command, strings.NewReader(message), io.Discard); err != nil {
		return "", err
	}
	return file, nil
}

func (s *Server) removeWakeMessage(ctx context.Context, target instances.ShellTarget, file string) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	return s.provisioner.ExecCommandAgentByID(ctx, target, []string{"rm", "-f", "--", file}, io.Discard)
}

func (s *Server) deliverWakeCommand(ctx context.Context, target instances.ShellTarget, agentID string, questionID int64, sessionID string, wake *v1alpha1.AgentInteractiveWakeSpec, messageFile string) chatapi.DeliveryResult {
	checkScript := wakeCommandScript(wake.Check, false)
	if checkScript == "" {
		return wakeFailed(wakeAdvice(questionID))
	}
	check := []string{"env", wake.SessionEnv + "=" + sessionID, "AGENTHIVE_WAKE_SESSION=" + sessionID, "/bin/sh", "-c", checkScript}
	checkCtx, cancel := context.WithTimeout(ctx, chatWakeExecTimeout)
	var out bytes.Buffer
	err := s.execSessionCommand(checkCtx, target, check, &out)
	cancel()
	open := err == nil
	if err != nil {
		var exit utilsexec.ExitError
		if errors.As(err, &exit) && exit.ExitStatus() == 3 {
			open = false
		} else {
			return wakePending("The agent session status couldn't be checked.")
		}
	}
	if open {
		if len(wake.Send) == 0 {
			return wakePendingAfter(fmt.Sprintf("The session is open but isn't waiting for this answer. Tell it in the terminal: ah answer %d", questionID), 60)
		}
		if err := s.runWakeCommand(ctx, target, wake.SessionEnv, sessionID, questionID, wake.Send, messageFile); err != nil {
			return wakePending("The answer is waiting for the agent session.")
		}
		return chatapi.DeliveryResult{State: chatapi.DeliveryDelivered}
	}
	return s.resumeWakeSession(ctx, target, agentID, questionID, wake.SessionEnv, sessionID, wake.Resume, messageFile)
}

func wakeCommandScript(command []string, withMessage bool) string {
	if len(command) == 0 || command[0] == "" {
		return ""
	}
	args := make([]string, 0, len(command))
	for _, arg := range command {
		switch arg {
		case "$AGENTHIVE_WAKE_SESSION":
			args = append(args, `"$AGENTHIVE_WAKE_SESSION"`)
		case "$AGENTHIVE_WAKE_MESSAGE":
			if !withMessage {
				return ""
			}
			args = append(args, `"$AGENTHIVE_WAKE_MESSAGE"`)
		default:
			args = append(args, shellQuoteWakeArg(arg))
		}
	}
	script := "set -eu; "
	if withMessage {
		script += `AGENTHIVE_WAKE_MESSAGE=$(cat -- "$AGENTHIVE_WAKE_MESSAGE_FILE"; printf '__AGENTHIVE_WAKE_END__'); AGENTHIVE_WAKE_MESSAGE=${AGENTHIVE_WAKE_MESSAGE%__AGENTHIVE_WAKE_END__}; rm -f -- "$AGENTHIVE_WAKE_MESSAGE_FILE"; export AGENTHIVE_WAKE_MESSAGE; `
	}
	return script + "exec " + strings.Join(args, " ")
}

func shellQuoteWakeArg(arg string) string {
	return "'" + strings.ReplaceAll(arg, "'", "'\\''") + "'"
}

func (s *Server) runWakeCommand(ctx context.Context, target instances.ShellTarget, sessionEnv, sessionID string, questionID int64, command []string, messageFile string) error {
	script := wakeCommandScript(command, true)
	if script == "" {
		return errors.New("empty wake command")
	}
	args := []string{"env", sessionEnv + "=" + sessionID, "AGENTHIVE_WAKE_SESSION=" + sessionID, "AGENTHIVE_WAKE_QUESTION=" + strconv.FormatInt(questionID, 10), "AGENTHIVE_WAKE_MESSAGE_FILE=" + messageFile, "/bin/sh", "-c", script}
	ctx, cancel := context.WithTimeout(ctx, chatWakeExecTimeout)
	defer cancel()
	return s.execSessionCommand(ctx, target, args, io.Discard)
}

func (s *Server) resumeWakeSession(ctx context.Context, target instances.ShellTarget, agentID string, questionID int64, sessionEnv, sessionID string, command []string, messageFile string) chatapi.DeliveryResult {
	script := wakeCommandScript(command, true)
	if script == "" {
		return wakeFailed("The agent definition has no usable resume command.")
	}
	lock := s.sessionLock(agentID)
	lock.Lock()
	defer lock.Unlock()
	var output bytes.Buffer
	listCtx, cancel := context.WithTimeout(ctx, chatWakeExecTimeout)
	err := s.execSessionCommand(listCtx, target, []string{"tmux", "list-sessions", "-F", "#{session_name}"}, &output)
	cancel()
	if err != nil {
		output.Reset()
	}
	used := map[string]bool{}
	for _, name := range strings.Fields(output.String()) {
		if validSessionName.MatchString(name) {
			used[name] = true
		}
	}
	startedFile := fmt.Sprintf("/tmp/agenthive-wake-started-%d", questionID)
	answerTab := "answer-" + strconv.FormatInt(questionID, 10)
	if used[answerTab] || (used["agent"] && s.execSessionCommand(ctx, target, []string{"/bin/sh", "-c", "[ \"$(cat -- \"$1\")\" = agent ]", "wake", startedFile}, io.Discard) == nil) {
		return chatapi.DeliveryResult{State: chatapi.DeliveryDelivered}
	}
	tab := "agent"
	if used[tab] {
		if len(used) >= maxAgentSessions {
			return wakePending("All 4 terminal tabs are in use. Close one to continue this session.")
		}
		tab = "answer-" + strconv.FormatInt(questionID, 10)
		if !validSessionName.MatchString(tab) {
			return wakeFailed("The answer tab name is invalid.")
		}
		if used[tab] {
			return wakePending("The answer tab is already opening.")
		}
	}
	deliveredFile := fmt.Sprintf("/tmp/agenthive-wake-delivered-%d", questionID)
	cleanupCtx, cleanupCancel := context.WithTimeout(ctx, chatWakeExecTimeout)
	_ = s.execSessionCommand(cleanupCtx, target, []string{"rm", "-f", "--", deliveredFile}, io.Discard)
	cleanupCancel()
	startedCtx, startedCancel := context.WithTimeout(ctx, chatWakeExecTimeout)
	_ = s.execSessionCommand(startedCtx, target, []string{"rm", "-f", "--", startedFile}, io.Discard)
	startedCancel()
	commandArgs := []string{"env", "AGENTHIVE_WAKE_SESSION=" + sessionID, "AGENTHIVE_WAKE_QUESTION=" + strconv.FormatInt(questionID, 10), "AGENTHIVE_WAKE_MESSAGE_FILE=" + messageFile, "AGENTHIVE_WAKE_DELIVERED_FILE=" + deliveredFile, "/etc/agent-entrypoint/agenthive-session-wake", tab, script, startedFile}
	startCtx, startCancel := context.WithTimeout(ctx, chatWakeExecTimeout)
	err = s.execSessionCommand(startCtx, target, commandArgs, io.Discard)
	startCancel()
	if err != nil {
		var exit utilsexec.ExitError
		if errors.As(err, &exit) && (exit.ExitStatus() == 126 || exit.ExitStatus() == 127) {
			cleanupCtx, cleanupCancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
			_ = s.execSessionCommand(cleanupCtx, target, []string{"rm", "-f", "--", startedFile}, io.Discard)
			cleanupCancel()
			return wakeFailed(fmt.Sprintf("The terminal can't be resumed. Tell it in its terminal: ah answer %d", questionID))
		}
		return wakePending("The answer session couldn't be started yet.")
	}
	timer := time.NewTimer(3 * time.Second)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return wakePending("The answer session is starting.")
	case <-timer.C:
	}
	checkCtx, checkCancel := context.WithTimeout(ctx, chatWakeExecTimeout)
	defer checkCancel()
	var checkOut bytes.Buffer
	if err := s.execSessionCommand(checkCtx, target, []string{"tmux", "has-session", "-t", "=" + tab}, &checkOut); err != nil {
		var exit utilsexec.ExitError
		if errors.As(err, &exit) && exit.ExitStatus() == 1 {
			markerCtx, markerCancel := context.WithTimeout(ctx, chatWakeExecTimeout)
			markerErr := s.execSessionCommand(markerCtx, target, []string{"test", "-f", deliveredFile}, io.Discard)
			markerCancel()
			if markerErr == nil {
				_ = s.execSessionCommand(ctx, target, []string{"rm", "-f", "--", deliveredFile}, io.Discard)
				return chatapi.DeliveryResult{State: chatapi.DeliveryDelivered}
			}
			_ = s.execSessionCommand(ctx, target, []string{"rm", "-f", "--", startedFile}, io.Discard)
			return wakeFailed("The answer session ended before it could continue.")
		}
		return wakePending("The answer session is starting.")
	}
	_ = s.execSessionCommand(ctx, target, []string{"rm", "-f", "--", deliveredFile}, io.Discard)
	return chatapi.DeliveryResult{State: chatapi.DeliveryDelivered}
}
