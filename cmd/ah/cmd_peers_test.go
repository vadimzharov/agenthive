package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func TestOwnerAskInTaskKeepsSingleWaitRequest(t *testing.T) {
	var asks, takes int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/agent/questions":
			asks++
			_, _ = io.WriteString(w, `{"id":23,"status":"open"}`)
		case "/api/agent/questions/23/take":
			takes++
			var req struct {
				Wait int `json:"waitSeconds"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			if req.Wait == 0 {
				t.Errorf("owner answer unexpectedly used a no-wait request")
			}
			_, _ = io.WriteString(w, `{"id":23,"status":"answered","answer":{"text":"Proceed","by":"owner","channel":"web"}}`)
		default:
			t.Errorf("unexpected path: %s", r.URL.Path)
		}
	}))
	defer server.Close()
	c := &apiClient{base: server.URL, http: server.Client()}
	t.Setenv("AGENTHIVE_TASK_ID", "task-123")
	out := captureStdout(func() {
		if code := cmdAsk(c, []string{"owner", "Confirm?"}, false); code != 0 {
			t.Fatalf("cmdAsk returned %d", code)
		}
	})
	if asks != 1 || takes != 1 || !strings.Contains(out, "Proceed") {
		t.Fatalf("asks=%d takes=%d output=%q", asks, takes, out)
	}
}

func TestAskPeerNewAnd404Message(t *testing.T) {
	t.Setenv("AGENTHIVE_TASK_ID", "")
	var newConversation bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/agent/peers/ask" {
			t.Fatalf("path=%s", r.URL.Path)
		}
		var req struct {
			New bool `json:"new"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		newConversation = req.New
		_, _ = io.WriteString(w, `{"question":{"id":21,"status":"open"}}`)
	}))
	c := &apiClient{base: server.URL, http: server.Client()}
	_ = captureStdout(func() {
		if code := cmdAsk(c, []string{"--new", "--no-wait", "architect", "Review"}, true); code != 0 {
			t.Fatalf("cmdAsk returned %d", code)
		}
	})
	server.Close()
	if !newConversation {
		t.Fatal("--new was not sent")
	}

	missing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, `{"error":"There's no \"x\" in your team. Run: ah peers"}`, http.StatusNotFound)
	}))
	defer missing.Close()
	errText := captureStderr(func() { _ = cmdPeers(&apiClient{base: missing.URL, http: missing.Client()}, nil, false) })
	if !strings.Contains(errText, `There's no "x" in your team`) {
		t.Fatalf("lost server 404 message: %q", errText)
	}
}

func TestAskPeerRetries503AndPrintsSeparateSessionForTask(t *testing.T) {
	var requests int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		if requests == 1 {
			http.Error(w, `{"error":"unavailable"}`, http.StatusServiceUnavailable)
			return
		}
		_, _ = io.WriteString(w, `{"question":{"id":24,"status":"open","to":{"role":"architect","agentName":"claude-1"}},"separateSession":true}`)
	}))
	defer server.Close()
	c := &apiClient{base: server.URL, http: server.Client()}
	t.Setenv("AGENTHIVE_TASK_ID", "task-9")
	oldDelay, oldMax, oldWait := chatRetryDelay, chatRetryMaxDelay, chatAskWaitLimit
	chatRetryDelay, chatRetryMaxDelay, chatAskWaitLimit = time.Millisecond, time.Millisecond, time.Second
	t.Cleanup(func() { chatRetryDelay, chatRetryMaxDelay, chatAskWaitLimit = oldDelay, oldMax, oldWait })
	out := captureStdout(func() {
		if code := cmdAskPeer(c, []string{"architect", "--no-wait", "Review"}, false); code != 0 {
			t.Fatalf("cmdAskPeer returned %d", code)
		}
	})
	if requests != 2 || !strings.Contains(out, separateSessionHint) {
		t.Fatalf("requests=%d output=%q", requests, out)
	}
}

func TestAskPeerNoWaitPrintsSeparateSession(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"question":{"id":26,"status":"open","to":{"role":"architect"}},"separateSession":true}`)
	}))
	defer server.Close()
	c := &apiClient{base: server.URL, http: server.Client()}
	out := captureStdout(func() {
		if code := cmdAskPeer(c, []string{"architect", "Review", "--no-wait"}, false); code != 0 {
			t.Fatalf("cmdAskPeer returned %d", code)
		}
	})
	if !strings.Contains(out, separateSessionHint) || !strings.Contains(out, "26") {
		t.Fatalf("unexpected output: %q", out)
	}
}

func TestTaskAnswerTakesOnceAndFailedAnswerIsClear(t *testing.T) {
	var requests int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		var req struct {
			Wait int `json:"waitSeconds"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req.Wait != 0 {
			t.Errorf("task answer waited %d seconds", req.Wait)
		}
		_, _ = io.WriteString(w, `{"id":25,"status":"answered","to":{"role":"architect","agentName":"claude-1"},"answer":{"text":"The conversation was stopped.","failed":true}}`)
	}))
	defer server.Close()
	t.Setenv("AGENTHIVE_TASK_ID", "task-25")
	c := &apiClient{base: server.URL, http: server.Client()}
	out := captureStdout(func() {
		if code := cmdAnswer(c, []string{"25"}, false); code != 0 {
			t.Fatalf("cmdAnswer returned %d", code)
		}
	})
	if requests != 1 || !strings.Contains(out, "No answer from architect (claude-1): The conversation was stopped.") || !strings.Contains(out, "continue without it") {
		t.Fatalf("requests=%d output=%q", requests, out)
	}
}

func TestPausedPeerAskInTaskSaysRunEnds(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"question":{"id":26,"status":"open","to":{"role":"architect","agentName":"claude-1"}},"paused":true}`)
	}))
	defer server.Close()
	t.Setenv("AGENTHIVE_TASK_ID", "task-26")
	out := captureStdout(func() {
		_ = cmdAskPeer(&apiClient{base: server.URL, http: server.Client()}, []string{"architect", "question"}, false)
	})
	if !strings.Contains(out, "waits until your owner continues") || !strings.Contains(out, "Finish this run now") {
		t.Fatalf("paused task output=%q", out)
	}
}

// A held question can't be answered now, so the session parks at once. The
// text depends on how the agent type is continued.
func TestPausedPeerAskParksTheSession(t *testing.T) {
	for _, tc := range []struct{ name, session, wait, takeBody, want string }{
		{"native wake", "SESSION_FOR_TEST", "", `{"id":28,"status":"open"}`, "End your turn now. You will be continued"},
		{"background command", "SESSION_FOR_TEST", "background", `{"id":28,"status":"open"}`, "ah answer 28 --background"},
		{"no session", "", "", `{"id":28,"status":"open"}`, "Run `ah answer 28` later."},
		{"not parked", "SESSION_FOR_TEST", "", "", "Run `ah answer 28` later."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("AGENTHIVE_TASK_ID", "")
			t.Setenv("AGENTHIVE_SESSION_ENV", tc.session)
			t.Setenv("AGENTHIVE_SESSION_WAIT", tc.wait)
			parked := false
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/api/agent/peers/ask" {
					_, _ = io.WriteString(w, `{"question":{"id":28,"status":"open","to":{"role":"architect","agentName":"claude-1"}},"paused":true}`)
					return
				}
				body, _ := io.ReadAll(r.Body)
				parked = r.URL.Path == "/api/agent/questions/28/take" && strings.Contains(string(body), `"park":true`)
				if tc.takeBody == "" {
					w.WriteHeader(http.StatusServiceUnavailable)
				}
				_, _ = io.WriteString(w, tc.takeBody)
			}))
			defer server.Close()
			out := captureStdout(func() {
				if code := cmdAskPeer(&apiClient{base: server.URL, http: server.Client()}, []string{"architect", "question"}, false); code != 0 {
					t.Fatalf("cmdAskPeer returned %d", code)
				}
			})
			if !parked || !strings.Contains(out, "waits until your owner continues the two of you. ") || !strings.Contains(out, tc.want) {
				t.Fatalf("parked=%v output=%q", parked, out)
			}
		})
	}
}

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
	t.Setenv("AGENTHIVE_TASK_ID", "")
	t.Setenv("AGENTHIVE_SESSION_ENV", "")
	oldLimit := chatWaitLimit
	chatWaitLimit = 0
	t.Cleanup(func() { chatWaitLimit = oldLimit })
	var requests int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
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
	if requests != 1 || !strings.Contains(out, "Your teammate architect (claude-1) hasn't answered question 19 yet. Run `ah answer 19` later.") {
		t.Fatalf("requests=%d answer text doesn't tell how to retrieve the reply: %q", requests, out)
	}
}

// Only the first request may return at once. An open question to the owner is
// waited for afterwards, in a task as well.
func TestTaskAnswerWaitsForOwnerAfterFirstLook(t *testing.T) {
	var waits []int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Wait int `json:"waitSeconds"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		waits = append(waits, req.Wait)
		if len(waits) < 3 {
			_, _ = io.WriteString(w, `{"id":27,"status":"open"}`)
			return
		}
		_, _ = io.WriteString(w, `{"id":27,"status":"answered","answer":{"text":"Yes"}}`)
	}))
	defer server.Close()
	t.Setenv("AGENTHIVE_TASK_ID", "task-27")
	out := captureStdout(func() {
		if code := cmdAnswer(&apiClient{base: server.URL, http: server.Client()}, []string{"27"}, false); code != 0 {
			t.Fatalf("cmdAnswer returned %d", code)
		}
	})
	full := int(chatPollInterval.Seconds())
	if len(waits) != 3 || waits[0] != 0 || waits[1] != full || waits[2] != full || !strings.Contains(out, "Yes") {
		t.Fatalf("waits=%v output=%q", waits, out)
	}
}
