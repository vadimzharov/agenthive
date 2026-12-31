package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestPeersPrintsTeamAndTeammates(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/api/agent/peers" {
			t.Fatalf("request = %s %s", r.Method, r.URL.Path)
		}
		_, _ = io.WriteString(w, `{"teamName":"platform","role":"developer","peers":[{"role":"architect","name":"claude-1","type":"claude","status":"running","description":"reviews designs"}]}`)
	}))
	defer server.Close()
	c := &apiClient{base: server.URL, http: server.Client()}
	out := captureStdout(func() {
		if code := cmdPeers(c, nil, false); code != 0 {
			t.Fatalf("cmdPeers returned %d", code)
		}
	})
	if !strings.Contains(out, "Team: platform") || !strings.Contains(out, "architect") || !strings.Contains(out, "claude-1") {
		t.Fatalf("unexpected peers output: %q", out)
	}
}

func TestAskPeerInTaskEndsWithoutWaiting(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/agent/peers/ask" {
			t.Fatalf("request = %s %s", r.Method, r.URL.Path)
		}
		_, _ = io.WriteString(w, `{"question":{"id":19,"status":"waiting","to":{"role":"architect","agentName":"claude-1"}}}`)
	}))
	defer server.Close()
	c := &apiClient{base: server.URL, http: server.Client()}
	t.Setenv("AGENTHIVE_TASK_ID", "task-123")
	askedFile := t.TempDir() + "/asked"
	t.Setenv("AGENTHIVE_ASKED_FILE", askedFile)
	out := captureStdout(func() {
		if code := cmdAskPeer(c, []string{"architect", "Review this", "--no-wait"}, false); code != 0 {
			t.Fatalf("cmdAskPeer returned %d", code)
		}
	})
	if !strings.Contains(out, "Sent to architect (claude-1). Finish this run now, without a reply") {
		t.Fatalf("unexpected task output: %q", out)
	}
	if _, err := os.Stat(askedFile); err != nil {
		t.Fatalf("markAsked didn't create marker: %v", err)
	}
}

func TestAnswerParkNamesTeammate(t *testing.T) {
	oldLimit := chatWaitLimit
	chatWaitLimit = 0
	t.Cleanup(func() { chatWaitLimit = oldLimit })
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/agent/questions/19/take" {
			t.Fatalf("request path = %s", r.URL.Path)
		}
		_, _ = io.WriteString(w, `{"id":19,"status":"open","to":{"role":"architect","agentName":"claude-1"}}`)
	}))
	defer server.Close()
	c := &apiClient{base: server.URL, http: server.Client()}
	out := captureStdout(func() {
		if code := cmdAnswer(c, []string{"19"}, false); code != 0 {
			t.Fatalf("cmdAnswer returned %d", code)
		}
	})
	if !strings.Contains(out, "Your teammate architect (claude-1) hasn't answered") {
		t.Fatalf("answer text doesn't name teammate: %q", out)
	}
}
