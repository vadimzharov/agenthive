package apiserver

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/agentseeds"
	"github.com/vadimzharov/agenthive/internal/chatapi"
	"github.com/vadimzharov/agenthive/internal/instances"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	utilsexec "k8s.io/client-go/util/exec"
	"sigs.k8s.io/yaml"
)

func TestWakeCommandScriptReadsUntrustedTextFromPrivateFile(t *testing.T) {
	dir := t.TempDir()
	messageFile := filepath.Join(dir, "message")
	outFile := filepath.Join(dir, "received")
	text := "quotes ' \"; $(touch " + filepath.Join(dir, "injected") + ") `echo no`\n" + strings.Repeat("x", 16*1024)
	if err := os.WriteFile(messageFile, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	script := instances.WakeCommandScript([]string{"/bin/sh", "-c", `sleep 0.02; printf '%s' "$AGENTHIVE_WAKE_MESSAGE" > "$AGENTHIVE_WAKE_OUT"; test ! -e "$AGENTHIVE_WAKE_MESSAGE_FILE"`}, true)
	if strings.Contains(script, text) {
		t.Fatal("user text was embedded in the command script")
	}
	cmd := exec.Command("/bin/sh", "-c", script)
	cmd.Env = append(os.Environ(), "AGENTHIVE_WAKE_MESSAGE_FILE="+messageFile, "AGENTHIVE_WAKE_OUT="+outFile)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("wake script failed: %v (output bytes %d)", err, len(output))
	}
	got, err := os.ReadFile(outFile)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != text {
		t.Fatalf("wake script changed the answer text: got %d bytes, want %d; prefix=%q suffix=%q", len(got), len(text), got[:min(24, len(got))], got[max(0, len(got)-24):])
	}
	if _, err := os.Stat(messageFile); !os.IsNotExist(err) {
		t.Fatal("wake script did not remove its private input file")
	}
	if _, err := os.Stat(filepath.Join(dir, "injected")); !os.IsNotExist(err) {
		t.Fatal("answer text was executed as shell syntax")
	}
}

func TestSeedWakeCommandsRunWithStandIns(t *testing.T) {
	for _, seed := range agentseeds.Seeds() {
		var def v1alpha1.AgentDefinition
		if err := yaml.Unmarshal([]byte(seed.YAML), &def); err != nil {
			t.Fatal(err)
		}
		wake := def.Spec.Interactive.Wake
		if wake == nil {
			continue
		}
		t.Run(seed.ID, func(t *testing.T) {
			dir := t.TempDir()
			bin := filepath.Join(dir, "bin")
			if err := os.Mkdir(bin, 0o700); err != nil {
				t.Fatal(err)
			}
			for _, name := range []string{"codex", "claude", "pi", "opencode", "curl", "jq", "flock"} {
				body := `#!/bin/sh
case "$0" in
				  */curl) case " $* " in *"/api/session "*) printf '[{"id":"%s"}]' "$AGENTHIVE_WAKE_SESSION";; *) [ -z "${AGENTHIVE_CURL_FAIL:-}" ] || exit 22; cat > "$AGENTHIVE_CAPTURE";; esac ;;
  */jq) if [ "${1:-}" = "-r" ]; then cat >/dev/null; printf 'true'; else cat; fi ;;
  */flock) exit 1 ;;
  */opencode) printf '%s' "$*" > "$AGENTHIVE_CAPTURE_CLI" ;;
  *) printf '%s\0' "$@" > "$AGENTHIVE_CAPTURE" ;;
esac
`
				if err := os.WriteFile(filepath.Join(bin, name), []byte(body), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			home := filepath.Join(dir, "home")
			if err := os.MkdirAll(filepath.Join(home, ".claude/sessions"), 0o700); err != nil {
				t.Fatal(err)
			}
			claudeSession := fmt.Sprintf(`{"sessionId":"wake-session","pid":%d}`, os.Getpid())
			if err := os.WriteFile(filepath.Join(home, ".claude/sessions/session.json"), []byte(claudeSession), 0o600); err != nil {
				t.Fatal(err)
			}
			capture := filepath.Join(dir, "capture")
			captureCLI := filepath.Join(dir, "capture-cli")
			wakeID := fmt.Sprintf("wake-test-%d", os.Getpid())
			questionID := fmt.Sprint(os.Getpid())
			message := "quotes ' \"; $(touch no); `echo nope`\n" + strings.Repeat("x", 16*1024) + "\n"
			messageFile := filepath.Join(dir, "message")
			if err := os.WriteFile(messageFile, []byte(message), 0o600); err != nil {
				t.Fatal(err)
			}
			env := append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"), "HOME="+home, "AGENTHIVE_WAKE_SESSION="+wakeID, "AGENTHIVE_WAKE_QUESTION="+questionID, "AGENTHIVE_WAKE_MESSAGE_FILE="+messageFile, "AGENTHIVE_CAPTURE="+capture, "AGENTHIVE_CAPTURE_CLI="+captureCLI, "AGENTHIVE_WAKE_DELIVERED_FILE="+filepath.Join(dir, "delivered"), "AGENTHIVE_WAKE_MESSAGE="+message)
			if seed.ID == "codex" {
				lockDir := filepath.Join(home, ".codex/thread-writer-locks")
				if err := os.MkdirAll(lockDir, 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(lockDir, wakeID+".lock"), nil, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if seed.ID == "claude" {
				cmd := exec.Command("bash", "-c", "exec -a claude sleep 30")
				if err := cmd.Start(); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = cmd.Process.Kill(); _, _ = cmd.Process.Wait() })
				dead := fmt.Sprintf(`{"sessionId":%q,"pid":99999999}`, wakeID)
				live := fmt.Sprintf(`{"sessionId":%q,"pid":%d}`, wakeID, cmd.Process.Pid)
				if err := os.WriteFile(filepath.Join(home, ".claude/sessions/a-dead.json"), []byte(dead), 0o600); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(home, ".claude/sessions/z-live.json"), []byte(live), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			check := instances.WakeCommandScript(wake.Check, false)
			if err := runSeedWakeScript(check, env); err != nil {
				var exit *exec.ExitError
				if !errors.As(err, &exit) || exit.ExitCode() != 3 {
					t.Fatalf("check: %v", err)
				}
			}
			commands := [][]string{wake.Send, wake.Resume}
			for _, command := range commands {
				if len(command) == 0 {
					continue
				}
				if err := os.WriteFile(messageFile, []byte(message), 0o600); err != nil {
					t.Fatal(err)
				}
				script := instances.WakeCommandScript(command, true)
				if err := runSeedWakeScript(script, env); err != nil {
					t.Fatalf("command %q: %v", command[0], err)
				}
				if seed.ID == "pi" && len(wake.Send) != 0 && command[0] == wake.Send[0] {
					inboxFile := filepath.Join("/tmp/agenthive-chat-wake/inbox", wakeID, questionID)
					t.Cleanup(func() { _ = os.RemoveAll(filepath.Dir(inboxFile)) })
					got, err := os.ReadFile(inboxFile)
					if err != nil || string(got) != message {
						t.Fatalf("pi send did not stage the exact answer: %v", err)
					}
					continue
				}
				if seed.ID == "opencode" && reflect.DeepEqual(command, wake.Resume) {
					if _, err := os.Stat(captureCLI); err != nil {
						t.Fatalf("opencode resume command was not run: %v", err)
					}
				}
				got, err := os.ReadFile(capture)
				if err != nil {
					t.Fatal(err)
				}
				if seed.ID == "opencode" && command[0] == "/bin/sh" {
					if string(got) != message {
						t.Fatalf("opencode body changed: got %d bytes, want %d", len(got), len(message))
					}
				} else {
					args := strings.Split(string(got), "\x00")
					if len(args) < 2 || args[len(args)-2] != message {
						t.Fatalf("command %q did not receive exact answer text", command[0])
					}
				}
			}
			if seed.ID == "opencode" {
				if err := os.WriteFile(messageFile, []byte(message), 0o600); err != nil {
					t.Fatal(err)
				}
				_ = os.Remove(filepath.Join(dir, "delivered"))
				failEnv := append(append([]string(nil), env...), "AGENTHIVE_CURL_FAIL=1")
				if err := runSeedWakeScript(instances.WakeCommandScript(wake.Resume, true), failEnv); err == nil {
					t.Fatal("opencode resume succeeded after the prompt request failed")
				}
				if _, err := os.Stat(filepath.Join(dir, "delivered")); !os.IsNotExist(err) {
					t.Fatal("opencode marked a failed prompt delivered")
				}
			}
		})
	}
}

// opencode sets time.viewed only while its terminal has the focus.
func TestOpencodeWakeCheckFindsTheCurrentSession(t *testing.T) {
	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip("jq is not installed")
	}
	check := seedWakeCheck(t, "opencode")
	for _, tc := range []struct {
		name, sessions string
		want           int
	}{
		{"only session", `{"data":[{"id":"asked","time":{"created":10,"busy":11}}]}`, 0},
		{"newer session", `{"data":[{"id":"asked","time":{"created":10,"busy":11}},{"id":"new","time":{"created":20,"busy":21}}]}`, 3},
		{"newer session listed first", `{"data":[{"id":"new","time":{"created":20,"busy":21}},{"id":"asked","time":{"created":10,"busy":11}}]}`, 3},
		{"went back to the asking session", `{"data":[{"id":"asked","time":{"created":10,"busy":11,"viewed":30}},{"id":"new","time":{"created":20,"busy":21}}]}`, 0},
		{"sub-session is working", `{"data":[{"id":"asked","time":{"created":10,"busy":11}},{"id":"child","parentID":"asked","time":{"created":20,"busy":21}}]}`, 0},
		{"agent works on a conversation", `{"data":[{"id":"asked","time":{"created":10,"busy":11}},{"id":"chat","title":"Chat message","time":{"created":20,"busy":21}}]}`, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "curl"), []byte("#!/bin/sh\nprintf '%s' \"$TEST_SESSIONS\"\n"), 0o755); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command(check[0], check[1:]...)
			cmd.Env = append(os.Environ(), "PATH="+dir+":"+os.Getenv("PATH"), "AGENTHIVE_WAKE_SESSION=asked", "TEST_SESSIONS="+tc.sessions)
			_ = cmd.Run()
			if got := cmd.ProcessState.ExitCode(); got != tc.want {
				t.Fatalf("check exit code = %d, want %d", got, tc.want)
			}
		})
	}
}

func seedWakeCheck(t *testing.T, id string) []string {
	t.Helper()
	for _, seed := range agentseeds.Seeds() {
		if seed.ID != id {
			continue
		}
		var def v1alpha1.AgentDefinition
		if err := yaml.Unmarshal([]byte(seed.YAML), &def); err != nil {
			t.Fatal(err)
		}
		return def.Spec.Interactive.Wake.Check
	}
	t.Fatalf("no wake check for %s", id)
	return nil
}

// pi replaces its command line by its title, "pi".
func TestPiWakeCheckFindsTheOpenSession(t *testing.T) {
	if os.Getenv("AGENTHIVE_TEST_STAND_IN") != "" {
		time.Sleep(30 * time.Second)
		return
	}
	check := seedWakeCheck(t, "pi")
	for _, tc := range []struct {
		title string
		want  int
	}{
		{"pi", 0},
		{"/home/pi/.cache/agent-cli/@earendil-works/pi-coding-agent@1.12.0/bin/pi", 0},
		{"pip", 3},
		{"sleep", 3},
	} {
		t.Run(tc.title, func(t *testing.T) {
			// This test binary, sleeping under another name.
			process := exec.Command(os.Args[0], "-test.run=^TestPiWakeCheckFindsTheOpenSession$")
			process.Args[0] = tc.title
			process.Env = append(os.Environ(), "AGENTHIVE_TEST_STAND_IN=1")
			if err := process.Start(); err != nil {
				t.Fatal(err)
			}
			defer func() { _ = process.Process.Kill(); _ = process.Wait() }()
			id := fmt.Sprintf("test-check-%d", process.Process.Pid)
			dir := filepath.Join("/tmp/agenthive-chat-wake/sessions", id)
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			defer os.RemoveAll(dir)
			if err := os.WriteFile(filepath.Join(dir, "open"), []byte(strconv.Itoa(process.Process.Pid)), 0o600); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command(check[0], check[1:]...)
			cmd.Env = append(os.Environ(), "AGENTHIVE_WAKE_SESSION="+id)
			_ = cmd.Run()
			if got := cmd.ProcessState.ExitCode(); got != tc.want {
				t.Fatalf("check exit code = %d, want %d", got, tc.want)
			}
		})
	}
}

func runSeedWakeScript(script string, env []string) error {
	cmd := exec.Command("/bin/sh", "-c", script)
	cmd.Env = env
	output, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%w: %s", err, output)
	}
	return nil
}

type fakeChatTaskContinuation struct {
	record       instances.TaskRecord
	startRequest instances.TaskRequest
	startCalls   int
	err          error
}

func (f *fakeChatTaskContinuation) TaskRecord(context.Context, string, string) (instances.TaskRecord, error) {
	return f.record, f.err
}
func (f *fakeChatTaskContinuation) StartTask(_ context.Context, _ string, request instances.TaskRequest) (instances.TaskRecord, error) {
	f.startCalls++
	f.startRequest = request
	return instances.TaskRecord{}, f.err
}

func TestContinueChatTaskWithAnswerWaitsAndContinuesOriginalSession(t *testing.T) {
	q := chatapi.Question{ID: 42, AgentID: "agent-a", Origin: chatapi.Origin{TaskID: "task-a"}, Text: "Need a choice", Answer: &chatapi.Answer{Text: "choose the second option"}}
	t.Run("running task stays pending", func(t *testing.T) {
		f := &fakeChatTaskContinuation{record: instances.TaskRecord{Status: "Running"}}
		got := continueChatTaskWithAnswer(context.Background(), f, q)
		if got.State != chatapi.DeliveryPending || f.startCalls != 0 {
			t.Fatalf("result=%#v startCalls=%d", got, f.startCalls)
		}
	})
	t.Run("terminal task continues its session", func(t *testing.T) {
		f := &fakeChatTaskContinuation{record: instances.TaskRecord{Status: "Failed"}}
		got := continueChatTaskWithAnswer(context.Background(), f, q)
		if got.State != chatapi.DeliveryDelivered || f.startCalls != 1 {
			t.Fatalf("result=%#v startCalls=%d", got, f.startCalls)
		}
		if f.startRequest.ContinueTask != q.Origin.TaskID || f.startRequest.Instructions != instances.ChatWakeMessage(q) {
			t.Fatalf("continuation request = %#v", f.startRequest)
		}
	})
}

func TestDeliverChatAnswerAgentReadinessAndSessionBranches(t *testing.T) {
	t.Run("gone agent fails", func(t *testing.T) {
		s := newOwnershipTestServer(t).Server
		got := s.DeliverChatAnswer(context.Background(), chatapi.Question{ID: 42, AgentID: "missing"})
		if got.State != chatapi.DeliveryFailed {
			t.Fatalf("delivery result = %#v", got)
		}
	})
	t.Run("stopped agent waits", func(t *testing.T) {
		s := newOwnershipTestServer(t)
		spec := wakeTestSpec("bcdfghjklmnp", instances.AgentOpenCode)
		spec.Stopped = true
		if err := s.store.Reserve(context.Background(), spec, "request-stopped"); err != nil {
			t.Fatal(err)
		}
		got := s.DeliverChatAnswer(context.Background(), chatapi.Question{ID: 42, AgentID: spec.ID})
		if got.State != chatapi.DeliveryPending {
			t.Fatalf("delivery result = %#v", got)
		}
	})
	t.Run("starting agent waits", func(t *testing.T) {
		s := newOwnershipTestServer(t)
		spec := wakeTestSpec("bcdfghjklmnp", instances.AgentOpenCode)
		if err := s.store.Reserve(context.Background(), spec, "request-starting"); err != nil {
			t.Fatal(err)
		}
		got := s.DeliverChatAnswer(context.Background(), chatapi.Question{ID: 42, AgentID: spec.ID})
		if got.State != chatapi.DeliveryPending {
			t.Fatalf("delivery result = %#v", got)
		}
	})
	t.Run("missing session fails with terminal advice", func(t *testing.T) {
		s := newOwnershipTestServer(t)
		spec := wakeTestSpec("bcdfghjklmnp", instances.AgentOpenCode)
		if err := s.store.Reserve(context.Background(), spec, "request-session"); err != nil {
			t.Fatal(err)
		}
		if _, err := s.k8s.CoreV1().Pods(spec.Namespace).Create(context.Background(), &corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{Name: spec.WorkloadName + "-0", Namespace: spec.Namespace},
			Status:     corev1.PodStatus{Phase: corev1.PodRunning, ContainerStatuses: []corev1.ContainerStatus{{Name: "agent", Ready: true}}},
		}, metav1.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
		got := s.DeliverChatAnswer(context.Background(), chatapi.Question{ID: 42, AgentID: spec.ID})
		if got.State != chatapi.DeliveryFailed || !strings.Contains(got.Detail, "ah answer 42") {
			t.Fatalf("delivery result = %#v", got)
		}
	})
}

func wakeTestSpec(id string, agentType instances.AgentType) instances.StoredSpec {
	return instances.StoredSpec{Name: "wake-test", ID: id, Namespace: "hive-" + id, Mode: "persistent", AgentType: agentType, WorkloadName: "agent-test"}
}

func TestDeliverChatAnswerRejectsUnsafeSessionAndMissingWake(t *testing.T) {
	for _, tc := range []struct {
		name      string
		agentType instances.AgentType
		sessionID string
	}{
		{name: "unsafe session ID", agentType: instances.AgentOpenCode, sessionID: "bad/session"},
		{name: "definition without wake", agentType: "custom", sessionID: "session-1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newOwnershipTestServer(t)
			spec := wakeTestSpec("bcdfghjklmnp", tc.agentType)
			if err := s.store.Reserve(context.Background(), spec, "request-wake"); err != nil {
				t.Fatal(err)
			}
			if _, err := s.k8s.CoreV1().Pods(spec.Namespace).Create(context.Background(), &corev1.Pod{
				ObjectMeta: metav1.ObjectMeta{Name: spec.WorkloadName + "-0", Namespace: spec.Namespace},
				Status:     corev1.PodStatus{Phase: corev1.PodRunning, ContainerStatuses: []corev1.ContainerStatus{{Name: "agent", Ready: true}}},
			}, metav1.CreateOptions{}); err != nil {
				t.Fatal(err)
			}
			got := s.DeliverChatAnswer(context.Background(), chatapi.Question{ID: 42, AgentID: spec.ID, Origin: chatapi.Origin{SessionID: tc.sessionID}})
			if got.State != chatapi.DeliveryFailed || !strings.Contains(got.Detail, "ah answer 42") {
				t.Fatalf("delivery result = %#v", got)
			}
		})
	}
}

type fakeWakeExecutor struct {
	mu              sync.Mutex
	closed          bool
	checkError      bool
	startEnds       bool
	resumeDelivered bool
	sessions        map[string]bool
	commands        [][]string
}

func (f *fakeWakeExecutor) ExecCommandAgentByID(_ context.Context, _ instances.ShellTarget, command []string, stdout io.Writer) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.commands = append(f.commands, append([]string(nil), command...))
	if len(command) > 0 && command[0] == "env" {
		if strings.Contains(strings.Join(command, " "), "agenthive-session-wake") {
			if !f.startEnds {
				i := slices.Index(command, "/etc/agent-entrypoint/agenthive-session-wake")
				if i >= 0 && i+1 < len(command) {
					f.sessions[command[i+1]] = true
				}
			}
			return nil
		}
		if strings.Contains(strings.Join(command, " "), "AGENTHIVE_WAKE_MESSAGE_FILE=") {
			return nil
		}
		if f.checkError {
			return errors.New("check failed")
		}
		if f.closed {
			return utilsexec.CodeExitError{Err: errors.New("closed"), Code: 3}
		}
		return nil
	}
	if len(command) >= 2 && command[0] == "tmux" && command[1] == "list-sessions" {
		var names []string
		for name := range f.sessions {
			names = append(names, name)
		}
		sort.Strings(names)
		_, _ = io.WriteString(stdout, strings.Join(names, "\n"))
		return nil
	}
	if len(command) >= 2 && command[0] == "tmux" && command[1] == "new-session" {
		if !f.startEnds {
			f.sessions[command[4]] = true
		}
		return nil
	}
	if len(command) >= 2 && command[0] == "tmux" && command[1] == "has-session" {
		name := strings.TrimPrefix(command[len(command)-1], "=")
		if !f.sessions[name] {
			return utilsexec.CodeExitError{Err: errors.New("session ended"), Code: 1}
		}
		return nil
	}
	if len(command) >= 3 && command[0] == "test" && command[1] == "-f" {
		if f.resumeDelivered {
			return nil
		}
		return utilsexec.CodeExitError{Err: errors.New("marker absent"), Code: 1}
	}
	if len(command) > 0 && command[0] == "rm" {
		return nil
	}
	return fmt.Errorf("unexpected wake command")
}

func TestDeliverWakeCommandOpenSessionBranches(t *testing.T) {
	newServer := func(f *fakeWakeExecutor) *Server {
		s := &Server{sessionsLocks: map[string]*sync.Mutex{}}
		s.sessionCommandExecutor = f
		return s
	}
	wake := &v1alpha1.AgentInteractiveWakeSpec{SessionEnv: "AGENT_SESSION", Check: []string{"/bin/sh", "-c", "true"}, Resume: []string{"agent", "$AGENTHIVE_WAKE_MESSAGE"}}
	t.Run("open without send retries with advice", func(t *testing.T) {
		got := newServer(&fakeWakeExecutor{sessions: map[string]bool{}}).deliverWakeCommand(context.Background(), instances.ShellTarget{}, "agent-a", 42, "session-a", wake, "/tmp/message")
		if got.State != chatapi.DeliveryPending || !strings.Contains(got.Detail, "ah answer 42") {
			t.Fatalf("delivery result = %#v", got)
		}
	})
	t.Run("open with send reports success", func(t *testing.T) {
		fake := &fakeWakeExecutor{sessions: map[string]bool{}}
		wakeWithSend := *wake
		wakeWithSend.Send = []string{"codex", "queue", "$AGENTHIVE_WAKE_SESSION", "$AGENTHIVE_WAKE_MESSAGE"}
		got := newServer(fake).deliverWakeCommand(context.Background(), instances.ShellTarget{}, "agent-a", 43, "session-a", &wakeWithSend, "/tmp/message")
		if got.State != chatapi.DeliveryDelivered {
			t.Fatalf("delivery result = %#v", got)
		}
		for _, arg := range fake.commands[1] {
			if strings.Contains(arg, "owner answer") {
				t.Fatal("answer text appeared in the exec command")
			}
		}
	})
	t.Run("open check transport error retries", func(t *testing.T) {
		got := newServer(&fakeWakeExecutor{checkError: true, sessions: map[string]bool{}}).deliverWakeCommand(context.Background(), instances.ShellTarget{}, "agent-a", 44, "session-a", wake, "/tmp/message")
		if got.State != chatapi.DeliveryPending {
			t.Fatalf("delivery result = %#v", got)
		}
	})
}

func TestDeliverWakeCommandClosedSessionTabLimits(t *testing.T) {
	wake := &v1alpha1.AgentInteractiveWakeSpec{SessionEnv: "AGENT_SESSION", Check: []string{"/bin/sh", "-c", "true"}, Resume: []string{"agent", "$AGENTHIVE_WAKE_MESSAGE"}}
	newServer := func(f *fakeWakeExecutor) *Server {
		s := &Server{sessionsLocks: map[string]*sync.Mutex{}}
		s.sessionCommandExecutor = f
		return s
	}
	t.Run("uses default tab", func(t *testing.T) {
		fake := &fakeWakeExecutor{closed: true, sessions: map[string]bool{}}
		got := newServer(fake).deliverWakeCommand(context.Background(), instances.ShellTarget{}, "agent-a", 42, "session-a", wake, "/tmp/message")
		if got.State != chatapi.DeliveryDelivered || !fake.sessions["agent"] {
			t.Fatalf("result=%#v sessions=%v", got, fake.sessions)
		}
	})
	t.Run("four occupied tabs wait", func(t *testing.T) {
		fake := &fakeWakeExecutor{closed: true, sessions: map[string]bool{"agent": true, "tab-2": true, "tab-3": true, "tab-4": true}}
		got := newServer(fake).deliverWakeCommand(context.Background(), instances.ShellTarget{}, "agent-a", 45, "session-a", wake, "/tmp/message")
		if got.State != chatapi.DeliveryPending || !strings.Contains(got.Detail, "All 4 terminal tabs are in use") {
			t.Fatalf("delivery result = %#v", got)
		}
	})
	t.Run("uses answer tab beside an existing session", func(t *testing.T) {
		fake := &fakeWakeExecutor{closed: true, sessions: map[string]bool{"agent": true}}
		got := newServer(fake).deliverWakeCommand(context.Background(), instances.ShellTarget{}, "agent-a", 47, "session-a", wake, "/tmp/message")
		if got.State != chatapi.DeliveryDelivered || !fake.sessions["answer-47"] || !fake.sessions["agent"] {
			t.Fatalf("result=%#v sessions=%v", got, fake.sessions)
		}
	})
	t.Run("tab ending within three seconds fails", func(t *testing.T) {
		fake := &fakeWakeExecutor{closed: true, startEnds: true, sessions: map[string]bool{}}
		got := newServer(fake).deliverWakeCommand(context.Background(), instances.ShellTarget{}, "agent-a", 46, "session-a", wake, "/tmp/message")
		if got.State != chatapi.DeliveryFailed || !strings.Contains(got.Detail, "ended before") {
			t.Fatalf("delivery result = %#v", got)
		}
	})
	t.Run("delivered answer survives a tab that ends", func(t *testing.T) {
		fake := &fakeWakeExecutor{closed: true, startEnds: true, resumeDelivered: true, sessions: map[string]bool{}}
		got := newServer(fake).deliverWakeCommand(context.Background(), instances.ShellTarget{}, "agent-a", 48, "session-a", wake, "/tmp/message")
		if got.State != chatapi.DeliveryDelivered {
			t.Fatalf("delivery result = %#v", got)
		}
	})
}
