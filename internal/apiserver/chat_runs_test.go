package apiserver

import (
	"context"
	"fmt"
	"testing"
	"time"

	v1alpha1 "github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/actor"
	"github.com/vadimzharov/agenthive/internal/chatapi"
	"github.com/vadimzharov/agenthive/internal/instances"
)

func newChatRuns(s *testServer, fake *conversationFake) (*chatRuns, context.Context) {
	return &chatRuns{service: fake, provisioner: s.provisioner, paused: func() bool { return false }}, actor.WithRole(actor.With(context.Background(), "chat"), "admin")
}

func testRun() chatapi.Run {
	return chatapi.Run{ID: chatTestRun, AgentID: chatTestAgent, Owner: "local:bob", TimeoutSeconds: 60, FirstTriedAt: time.Now(), Message: &chatapi.Item{Text: "hello"}}
}

func TestStartingARunReportsWhatHappened(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*instances.StoredSpec)
		setup  func(*testServer)
		run    func(*chatapi.Run)
		state  chatapi.RunState
		detail string
	}{
		{name: "accepted", state: chatapi.RunAccepted},
		{name: "stopped", change: func(s *instances.StoredSpec) { s.Stopped = true }, state: chatapi.RunRejected, detail: "The agent is stopped."},
		{name: "new owner", change: func(s *instances.StoredSpec) { s.Owner = "local:alice" }, state: chatapi.RunRejected, detail: "The agent has another owner now."},
		{name: "Chat removed", change: func(s *instances.StoredSpec) { s.Capabilities = nil }, state: chatapi.RunRejected, detail: "The agent doesn't have the Chat capability."},
		{name: "deleted", run: func(r *chatapi.Run) { r.AgentID = "zzz123def456" }, state: chatapi.RunRejected, detail: "The agent was deleted."},
		{name: "restarting", setup: restartingAgent, state: chatapi.RunRetry, detail: "The agent is starting or restarting."},
		{name: "restarting for too long", setup: restartingAgent, run: func(r *chatapi.Run) { r.FirstTriedAt = time.Now().Add(-chatapi.MaxRestartWait - time.Minute) }, state: chatapi.RunRejected, detail: "The agent didn't become ready in time."},
		{name: "queue full for long", setup: func(s *testServer) {
			for i := 0; i < 10; i++ {
				if _, err := s.store.CreateTaskRequest(context.Background(), chatTestAgent, instances.TaskRequest{Instructions: fmt.Sprint(i)}, "local:bob"); err != nil {
					panic(err)
				}
			}
		}, run: func(r *chatapi.Run) { r.FirstTriedAt = time.Now().Add(-time.Hour) }, state: chatapi.RunRetry, detail: "Too many tasks wait for this agent."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newTestServer(t)
			addChatAgent(t, s, tc.change)
			if tc.setup != nil {
				tc.setup(s)
			}
			run := testRun()
			if tc.run != nil {
				tc.run(&run)
			}
			fake := newConversationFake("local:bob")
			c, ctx := newChatRuns(s, fake)
			c.start(ctx, run)
			if len(fake.updates) != 1 || fake.updates[0].State != tc.state || fake.updates[0].Detail != tc.detail || (tc.state == chatapi.RunRetry) != (fake.updates[0].RetryAfterSeconds > 0) {
				t.Fatalf("updates = %+v", fake.updates)
			}
			want := instances.ChatRunUnknown
			if tc.state == chatapi.RunAccepted {
				want = instances.ChatRunQueued
			}
			if got, err := s.provisioner.ChatRunState(ctx, run.AgentID, run.ID); err != nil || got != want {
				t.Fatalf("state on the cluster = %q, %v", got, err)
			}
		})
	}
}

func restartingAgent(s *testServer) {
	if err := s.store.UpdateStatus(context.Background(), chatTestAgent, func(st *v1alpha1.AgentInstanceStatus) { st.WorkloadPhase = string(instances.PhaseStarting) }); err != nil {
		panic(err)
	}
}

func TestRunStoppedOrDeletedWhileItWasStarted(t *testing.T) {
	ended := time.Now()
	for name, change := range map[string]func(*conversationFake){
		"stopped": func(f *conversationFake) { f.run.EndedAt = &ended },
		"deleted": func(f *conversationFake) { f.runErr = chatapi.ErrRunNotFound },
	} {
		s := newTestServer(t)
		addChatAgent(t, s, nil)
		fake := newConversationFake("local:bob")
		change(fake)
		c, ctx := newChatRuns(s, fake)
		c.start(ctx, testRun())
		requests, err := s.store.ListTaskRequests(ctx, chatTestAgent)
		if err != nil || len(requests) != 1 || requests[0].Labels["agenthive.io/task-state"] != "cancel-requested" {
			t.Errorf("%s: the run isn't cancelled: %v, %v", name, requests, err)
		}
	}
}

func TestResultsAreKeptUntilTheChatServiceHasThem(t *testing.T) {
	s := newTestServer(t)
	addChatAgent(t, s, nil)
	fake := newConversationFake("local:bob")
	c, ctx := newChatRuns(s, fake)
	pending := func() int {
		results, err := s.provisioner.PendingChatRunResults(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return len(results)
	}
	for _, tc := range []struct {
		err             error
		calls, leftOver int
	}{
		{chatapi.ErrUnavailable, 1, 1},
		{nil, 1, 0},
		{chatapi.ErrRunNotFound, 1, 0},
		// Refused, and the short failure is refused too: try again later.
		{chatapi.ErrInvalid, 2, 1},
	} {
		if err := s.store.SaveChatRunResult(ctx, chatTestAgent, chatTestRun, chatapi.RunResult{Outcome: chatapi.RunSucceeded, Handoff: "reply"}); err != nil {
			t.Fatal(err)
		}
		fake.finishErr, fake.finishes = tc.err, nil
		c.reportResults(ctx)
		if len(fake.finishes) != tc.calls || fake.finishes[0].Handoff != "reply" || pending() != tc.leftOver {
			t.Fatalf("%v: %d reports, %d left", tc.err, len(fake.finishes), pending())
		}
	}
}

func TestActiveRunsAreComparedWithTheCluster(t *testing.T) {
	s := newTestServer(t)
	addChatAgent(t, s, nil)
	fake := newConversationFake("local:bob")
	c, ctx := newChatRuns(s, fake)
	check := func(agent string, age time.Duration, want string) {
		t.Helper()
		fake.finishes = nil
		fake.active = []chatapi.ActiveRun{{ID: chatTestRun, AgentID: agent, AcceptedAt: time.Now().Add(-age)}}
		c.checkActive(ctx)
		if want == "" && len(fake.finishes) == 0 {
			return
		}
		if len(fake.finishes) != 1 || fake.finishes[0].Outcome != chatapi.RunFailed || fake.finishes[0].Reason != want {
			t.Fatalf("finishes = %+v, want %q", fake.finishes, want)
		}
	}
	check(chatTestAgent, time.Minute, "")
	check(chatTestAgent, 3*time.Minute, chatRunLost)
	check("zzz123def456", time.Second, "The agent was deleted.")
	if err := s.provisioner.StartChatRun(ctx, chatTestAgent, chatTestRun, "", "x", 60); err != nil {
		t.Fatal(err)
	}
	check(chatTestAgent, time.Hour, "")
	if err := s.store.SaveChatRunResult(ctx, chatTestAgent, chatTestRun, chatapi.RunResult{}); err != nil {
		t.Fatal(err)
	}
	check(chatTestAgent, time.Hour, "")
}

func TestDirectoryIsSentOnChangeAndAgainAfterAMinute(t *testing.T) {
	s := newTestServer(t)
	addChatAgent(t, s, nil)
	fake := newConversationFake("local:bob")
	c, ctx := newChatRuns(s, fake)
	c.syncDirectory(ctx)
	c.syncDirectory(ctx)
	if fake.puts != 1 || len(fake.directory) != 1 || fake.directory[0].ID != chatTestAgent || fake.directory[0].Name != "chat-agent" || fake.directory[0].Owner != "local:bob" {
		t.Fatalf("%d sent, directory = %+v", fake.puts, fake.directory)
	}
	c.directoryAt = time.Now().Add(-2 * chatRunAudit)
	c.syncDirectory(ctx)
	if fake.puts != 2 {
		t.Fatal("an unchanged directory isn't sent again")
	}
}

func TestDeliveryStopsWithItsContextAndWaitsWhilePaused(t *testing.T) {
	s := newTestServer(t)
	ctx, cancel := context.WithCancel(context.Background())
	// The fake panics if it's asked for runs.
	c := &chatRuns{service: &conversationFake{}, provisioner: s.provisioner, paused: func() bool { return true }}
	done := make(chan struct{})
	go func() { defer close(done); c.deliver(ctx) }()
	time.Sleep(20 * time.Millisecond)
	cancel()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("delivery doesn't stop")
	}
}
