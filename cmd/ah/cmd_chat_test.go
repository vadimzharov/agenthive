package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/vadimzharov/agenthive/internal/chatapi"
	"github.com/vadimzharov/agenthive/internal/chatstore"
)

func TestChatCommandsAgainstPersistentStore(t *testing.T) {
	store, err := chatstore.Open(t.TempDir()+"/chat.db", nil)
	if err != nil {
		t.Fatal(err)
	}
	created := make(chan int64, 4)
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/agent/questions", func(w http.ResponseWriter, r *http.Request) {
		agentID, agentName, owner, ok := e2eAgentKey(r)
		if !ok {
			http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
			return
		}
		var req struct {
			Kind      chatapi.Kind `json:"kind"`
			Text      string       `json:"text"`
			SessionID string       `json:"sessionId"`
			TaskID    string       `json:"taskId"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, `{"error":"bad request"}`, http.StatusBadRequest)
			return
		}
		q, err := store.Ask(r.Context(), chatapi.NewQuestion{Kind: req.Kind, Text: req.Text, AgentID: agentID, AgentName: agentName, Owner: owner, Origin: chatapi.Origin{SessionID: req.SessionID, TaskID: req.TaskID}})
		if err != nil {
			http.Error(w, `{"error":"ask failed"}`, http.StatusBadRequest)
			return
		}
		created <- q.ID
		writeE2EJSON(w, http.StatusCreated, q)
	})
	mux.HandleFunc("POST /api/agent/questions/{id}/take", func(w http.ResponseWriter, r *http.Request) {
		agentID, _, _, ok := e2eAgentKey(r)
		if !ok {
			http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
			return
		}
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		var req chatapi.Take
		if err == nil {
			err = json.NewDecoder(r.Body).Decode(&req)
		}
		if err != nil {
			http.Error(w, `{"error":"bad request"}`, http.StatusBadRequest)
			return
		}
		q, err := store.Take(r.Context(), id, chatapi.Take{AgentID: agentID, WaitSeconds: req.WaitSeconds, Park: req.Park})
		if err != nil {
			http.Error(w, `{"error":"question not found"}`, http.StatusNotFound)
			return
		}
		writeE2EJSON(w, http.StatusOK, q)
	})
	mux.HandleFunc("POST /api/chat/questions/{id}/answer", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer owner-key" {
			http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
			return
		}
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		var req struct {
			Text string `json:"text"`
		}
		if err == nil {
			err = json.NewDecoder(r.Body).Decode(&req)
		}
		if err != nil {
			http.Error(w, `{"error":"bad request"}`, http.StatusBadRequest)
			return
		}
		q, err := store.AnswerQuestion(r.Context(), id, chatapi.Answer{Text: req.Text, By: "local:owner", Channel: chatapi.ChannelWeb})
		if err != nil {
			http.Error(w, `{"error":"answer failed"}`, http.StatusBadRequest)
			return
		}
		writeE2EJSON(w, http.StatusOK, q)
	})
	server := httptest.NewServer(mux)
	defer server.Close()
	t.Setenv("AGENTHIVE_URL", server.URL)
	t.Setenv("AGENTHIVE_API_KEY", "agent-a-key")
	t.Setenv("AGENTHIVE_SESSION_ENV", "CHAT_E2E_SESSION")
	t.Setenv("CHAT_E2E_SESSION", "session-live")

	oldWait, oldPoll, oldDelay, oldMax := chatWaitLimit, chatPollInterval, chatRetryDelay, chatRetryMaxDelay
	chatWaitLimit, chatPollInterval, chatRetryDelay, chatRetryMaxDelay = 2*time.Second, time.Second, time.Millisecond, 3*time.Millisecond
	defer func() {
		chatWaitLimit, chatPollInterval, chatRetryDelay, chatRetryMaxDelay = oldWait, oldPoll, oldDelay, oldMax
	}()
	firstOut := make(chan struct {
		output string
		code   int
	}, 1)
	go func() {
		code := 0
		output := captureStdout(func() {
			code = run([]string{"ask", "owner", "Should I proceed?"})
		})
		firstOut <- struct {
			output string
			code   int
		}{output: output, code: code}
	}()
	firstID := <-created
	if err := postE2EAnswer(server.URL, firstID, "Proceed with the migration."); err != nil {
		t.Fatal(err)
	}
	first := <-firstOut
	if first.code != 0 || strings.TrimSpace(first.output) != "Proceed with the migration." {
		t.Fatalf("ah ask output=%q exit=%d", first.output, first.code)
	}
	firstQuestion, err := store.Get(context.Background(), firstID)
	if err != nil || firstQuestion.Delivery != chatapi.DeliveryDelivered {
		t.Fatalf("first delivery=%+v err=%v", firstQuestion, err)
	}

	secondOutput := captureStdout(func() {
		if code := run([]string{"ask", "owner", "--no-wait", "Which option?"}); code != 0 {
			t.Fatalf("ah ask --no-wait exit=%d", code)
		}
	})
	secondID, err := strconv.ParseInt(strings.TrimSpace(secondOutput), 10, 64)
	if err != nil {
		t.Fatalf("ah ask --no-wait output=%q: %v", secondOutput, err)
	}
	chatWaitLimit, chatPollInterval = time.Millisecond, time.Second
	parkedOutput := captureStdout(func() {
		if code := run([]string{"answer", strconv.FormatInt(secondID, 10)}); code != 0 {
			t.Fatalf("ah answer exit=%d", code)
		}
	})
	if !strings.Contains(parkedOutput, "End your turn now") {
		t.Fatalf("parked answer output=%q", parkedOutput)
	}
	parked, err := store.Get(context.Background(), secondID)
	if err != nil || !parked.Parked || parked.Origin.SessionID != "session-live" {
		t.Fatalf("parked question=%+v err=%v", parked, err)
	}
	wrongAgent := apiClient{base: server.URL, key: "agent-b-key", http: server.Client()}
	body := []byte(`{"waitSeconds":0,"park":false}`)
	_, status, err := wrongAgent.do(http.MethodPost, "/api/agent/questions/"+strconv.FormatInt(secondID, 10)+"/take", body)
	if err != nil || status != http.StatusNotFound {
		t.Fatalf("other agent take status=%d err=%v", status, err)
	}
	if err := postE2EAnswer(server.URL, secondID, "Choose option two."); err != nil {
		t.Fatal(err)
	}
	deliveries, err := store.Deliveries(context.Background(), 0)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, q := range deliveries {
		if q.ID == secondID && q.Origin.SessionID == "session-live" {
			found = true
		}
	}
	if !found {
		t.Fatalf("parked answer is not pending delivery with its session: %+v", deliveries)
	}
}

func e2eAgentKey(r *http.Request) (id, name, owner string, ok bool) {
	switch r.Header.Get("Authorization") {
	case "Bearer agent-a-key":
		return "agent-a", "Agent A", "local:owner", true
	case "Bearer agent-b-key":
		return "agent-b", "Agent B", "local:owner", true
	default:
		return "", "", "", false
	}
}

func writeE2EJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(value); err != nil {
		fmt.Fprintln(w, `{"error":"encode failed"}`)
	}
}

func postE2EAnswer(base string, id int64, text string) error {
	body, _ := json.Marshal(map[string]string{"text": text})
	req, err := http.NewRequest(http.MethodPost, base+"/api/chat/questions/"+strconv.FormatInt(id, 10)+"/answer", strings.NewReader(string(body)))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer owner-key")
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("owner answer status=%d", resp.StatusCode)
	}
	return nil
}

type chatRoundTripper func(*http.Request) (*http.Response, error)

func (f chatRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func chatTestClient(server *httptest.Server) *apiClient {
	return &apiClient{base: server.URL, http: server.Client()}
}

func TestAskNoWaitSendsTextAndOrigin(t *testing.T) {
	const text = "quotes ' \" $(echo safe) `echo safe`\nsecond line"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/agent/questions" {
			t.Fatalf("request = %s %s", r.Method, r.URL.Path)
		}
		var body map[string]string
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if body["text"] != text || body["kind"] != "question" || body["sessionId"] != "session-1" {
			t.Errorf("request body = %#v", body)
		}
		w.Write([]byte(`{"id":42,"status":"open"}`))
	}))
	defer server.Close()
	t.Setenv("AGENTHIVE_SESSION_ENV", "CHAT_TEST_SESSION")
	t.Setenv("CHAT_TEST_SESSION", "session-1")
	out := captureStdout(func() {
		if code := cmdAsk(chatTestClient(server), []string{"owner", "--no-wait", text}, false); code != 0 {
			t.Errorf("cmdAsk exit = %d", code)
		}
	})
	if strings.TrimSpace(out) != "42" {
		t.Fatalf("stdout = %q", out)
	}
}

func TestAskDoesNotResendAfterAmbiguousConnectionFailure(t *testing.T) {
	stored := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		stored++
		conn, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		_, _ = io.WriteString(conn, "HTTP/1.1 201 Created\r\nContent-Length: 100\r\nConnection: close\r\n\r\n{\"id\":42}")
		_ = conn.Close()
	}))
	defer server.Close()
	_, code := askOwner(chatTestClient(server), "question", "Should I continue?")
	if code != 1 || stored != 1 {
		t.Fatalf("exit=%d stored questions=%d; an ambiguous failure must not resend", code, stored)
	}
}

func TestAskRetriesConnectionRefusedAnd503Only(t *testing.T) {
	oldDelay, oldMax, oldLimit := chatRetryDelay, chatRetryMaxDelay, chatAskWaitLimit
	chatRetryDelay, chatRetryMaxDelay, chatAskWaitLimit = time.Millisecond, 2*time.Millisecond, time.Second
	defer func() { chatRetryDelay, chatRetryMaxDelay, chatAskWaitLimit = oldDelay, oldMax, oldLimit }()
	calls := 0
	client := &apiClient{base: "http://agenthive.test", http: &http.Client{Transport: chatRoundTripper(func(*http.Request) (*http.Response, error) {
		calls++
		if calls == 1 {
			return nil, syscall.ECONNREFUSED
		}
		if calls == 2 {
			return &http.Response{StatusCode: http.StatusServiceUnavailable, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"error":"Chat is off"}`))}, nil
		}
		return &http.Response{StatusCode: http.StatusCreated, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"id":42}`))}, nil
	})}}
	q, code := askOwner(client, "question", "Should I continue?")
	if code != 0 || q.ID != 42 || calls != 3 {
		t.Fatalf("question=%+v exit=%d requests=%d", q, code, calls)
	}
}

func TestAskStopsAfterTwoMinutesOf503(t *testing.T) {
	oldDelay, oldMax, oldLimit := chatRetryDelay, chatRetryMaxDelay, chatAskWaitLimit
	chatRetryDelay, chatRetryMaxDelay, chatAskWaitLimit = time.Millisecond, 2*time.Millisecond, 8*time.Millisecond
	defer func() { chatRetryDelay, chatRetryMaxDelay, chatAskWaitLimit = oldDelay, oldMax, oldLimit }()
	calls := 0
	client := &apiClient{base: "http://agenthive.test", http: &http.Client{Transport: chatRoundTripper(func(*http.Request) (*http.Response, error) {
		calls++
		return &http.Response{StatusCode: http.StatusServiceUnavailable, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"error":"Chat is off"}`))}, nil
	})}}
	var code int
	_ = captureStderr(func() { _, code = askOwner(client, "question", "Should I continue?") })
	if code != 1 || calls < 2 {
		t.Fatalf("exit=%d requests=%d; expected bounded retries", code, calls)
	}
}

func TestAskRejectsEmptyTextBeforeRequest(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { calls++ }))
	defer server.Close()
	var code int
	_ = captureStderr(func() { code = cmdAsk(chatTestClient(server), []string{"owner", ""}, false) })
	if code != 2 || calls != 0 {
		t.Fatalf("exit=%d requests=%d", code, calls)
	}
}

func TestAnswerAfterThreePolls(t *testing.T) {
	polls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		polls++
		if polls < 3 {
			w.Write([]byte(`{"id":42,"status":"open"}`))
			return
		}
		w.Write([]byte(`{"id":42,"status":"answered","answer":{"text":"go ahead"}}`))
	}))
	defer server.Close()
	out := captureStdout(func() {
		if code := cmdAnswer(chatTestClient(server), []string{"42", "--background"}, false); code != 0 {
			t.Errorf("cmdAnswer exit = %d", code)
		}
	})
	if polls != 3 || strings.TrimSpace(out) != "go ahead" {
		t.Fatalf("polls=%d stdout=%q", polls, out)
	}
}

func TestAnswerImmediately(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls++
		w.Write([]byte(`{"id":42,"status":"answered","answer":{"text":"ready"}}`))
	}))
	defer server.Close()
	out := captureStdout(func() { cmdAnswer(chatTestClient(server), []string{"42"}, false) })
	if calls != 1 || strings.TrimSpace(out) != "ready" {
		t.Fatalf("calls=%d stdout=%q", calls, out)
	}
}

func TestAnswerParksAfterTenMinutes(t *testing.T) {
	old := chatWaitLimit
	chatWaitLimit = time.Millisecond
	defer func() { chatWaitLimit = old }()
	check := t.TempDir() + "/check.sh"
	if err := os.WriteFile(check, []byte("exit 0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AGENTHIVE_SESSION_ENV", "CHAT_TEST_SESSION")
	t.Setenv("CHAT_TEST_SESSION", "open-session")
	t.Setenv("AGENTHIVE_WAKE_CHECK_FILE", check)
	parked := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req map[string]any
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatal(err)
		}
		parked = req["park"] == true
		w.Write([]byte(`{"id":42,"status":"open"}`))
	}))
	defer server.Close()
	out := captureStdout(func() { cmdAnswer(chatTestClient(server), []string{"42"}, false) })
	if !parked || !strings.Contains(out, "End your turn now") {
		t.Fatalf("parked=%v stdout=%q", parked, out)
	}
	// Claude Code: an open session is only continued by a waiting command.
	t.Setenv("AGENTHIVE_SESSION_WAIT", "background")
	out = captureStdout(func() { cmdAnswer(chatTestClient(server), []string{"42"}, false) })
	if strings.Contains(out, "You will be continued") || !strings.Contains(out, "ah answer 42 --background") {
		t.Fatalf("background wait: stdout=%q", out)
	}
	var number string
	hint := captureStderr(func() {
		number = captureStdout(func() { cmdAsk(chatTestClient(server), []string{"owner", "--no-wait", "Which one?"}, false) })
	})
	if number != "42\n" || !strings.Contains(hint, "ah answer 42 --background") {
		t.Fatalf("ask --no-wait: stdout=%q stderr=%q", number, hint)
	}
}

func TestAnswerRetriesNetworkFailure(t *testing.T) {
	calls := 0
	client := &apiClient{base: "http://agenthive.test", http: &http.Client{Transport: chatRoundTripper(func(r *http.Request) (*http.Response, error) {
		calls++
		if calls == 1 {
			return nil, errors.New("temporary network loss")
		}
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"id":42,"status":"answered","answer":{"text":"back online"}}`))}, nil
	})}}
	old := chatRetryDelay
	chatRetryDelay = time.Millisecond
	defer func() { chatRetryDelay = old }()
	out := captureStdout(func() { cmdAnswer(client, []string{"42", "--background"}, false) })
	if calls != 2 || strings.TrimSpace(out) != "back online" {
		t.Fatalf("calls=%d stdout=%q", calls, out)
	}
}

func TestAnswerRetries503WithBackoffAndStopsAtDeadline(t *testing.T) {
	oldWait, oldPoll, oldDelay, oldMax := chatWaitLimit, chatPollInterval, chatRetryDelay, chatRetryMaxDelay
	chatWaitLimit, chatPollInterval, chatRetryDelay, chatRetryMaxDelay = 12*time.Millisecond, time.Second, time.Millisecond, 3*time.Millisecond
	defer func() {
		chatWaitLimit, chatPollInterval, chatRetryDelay, chatRetryMaxDelay = oldWait, oldPoll, oldDelay, oldMax
	}()
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		http.Error(w, `{"error":"Chat is down"}`, http.StatusServiceUnavailable)
	}))
	defer server.Close()
	var code int
	errText := captureStderr(func() { code = cmdAnswer(chatTestClient(server), []string{"42"}, false) })
	if code != 1 || calls < 2 || !strings.Contains(errText, "Chat isn't available") {
		t.Fatalf("exit=%d requests=%d stderr=%q", code, calls, errText)
	}
}

func TestAnswerRetries503UntilServiceReturns(t *testing.T) {
	oldWait, oldPoll, oldDelay := chatWaitLimit, chatPollInterval, chatRetryDelay
	chatWaitLimit, chatPollInterval, chatRetryDelay = time.Second, time.Second, time.Millisecond
	defer func() { chatWaitLimit, chatPollInterval, chatRetryDelay = oldWait, oldPoll, oldDelay }()
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if calls == 1 {
			http.Error(w, `{"error":"temporarily down"}`, http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte(`{"id":42,"status":"answered","answer":{"text":"ready"}}`))
	}))
	defer server.Close()
	out := captureStdout(func() { _ = cmdAnswer(chatTestClient(server), []string{"42"}, false) })
	if calls != 2 || strings.TrimSpace(out) != "ready" {
		t.Fatalf("calls=%d stdout=%q", calls, out)
	}
}

func TestAnswerStopsWhenSessionClosed(t *testing.T) {
	check := t.TempDir() + "/check.sh"
	if err := os.WriteFile(check, []byte("exit 3\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AGENTHIVE_SESSION_ENV", "CHAT_TEST_SESSION")
	t.Setenv("CHAT_TEST_SESSION", "closed-session")
	t.Setenv("AGENTHIVE_WAKE_CHECK_FILE", check)
	called := false
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { called = true }))
	defer server.Close()
	out := captureStdout(func() { cmdAnswer(chatTestClient(server), []string{"42"}, false) })
	if called || !strings.Contains(out, "session that asked was closed") {
		t.Fatalf("called=%v stdout=%q", called, out)
	}
}

func TestChatSessionCheckOnlyTreatsExitThreeAsClosed(t *testing.T) {
	t.Setenv("AGENTHIVE_SESSION_ENV", "CHAT_TEST_SESSION")
	t.Setenv("CHAT_TEST_SESSION", "session")
	for _, tc := range []struct {
		name string
		body string
		want bool
	}{{"open", "exit 0\n", false}, {"check error", "exit 1\n", false}, {"closed", "exit 3\n", true}} {
		t.Run(tc.name, func(t *testing.T) {
			path := t.TempDir() + "/check.sh"
			if err := os.WriteFile(path, []byte(tc.body), 0o600); err != nil {
				t.Fatal(err)
			}
			t.Setenv("AGENTHIVE_WAKE_CHECK_FILE", path)
			err := checkChatSession()
			if errors.Is(err, errChatSessionClosed) != tc.want {
				t.Fatalf("checkChatSession() = %v, want closed=%v", err, tc.want)
			}
		})
	}
	t.Setenv("AGENTHIVE_WAKE_CHECK_FILE", t.TempDir()+"/missing-check.sh")
	if err := checkChatSession(); err != nil {
		t.Fatalf("missing wake check should not stop the wait: %v", err)
	}
	t.Setenv("CHAT_TEST_SESSION", "")
	if err := checkChatSession(); err != nil {
		t.Fatalf("empty session variable should not stop the wait: %v", err)
	}
}

func TestReadChatTextFromStdinPreservesBytes(t *testing.T) {
	text := strings.Repeat("x", 16*1024)
	f, err := os.CreateTemp(t.TempDir(), "chat-input")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(text); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Seek(0, 0); err != nil {
		t.Fatal(err)
	}
	old := os.Stdin
	os.Stdin = f
	defer func() { os.Stdin = old; f.Close() }()
	got, err := readChatText("-")
	if err != nil || got != text {
		t.Fatalf("stdin bytes=%d err=%v, want %d bytes unchanged", len(got), err, len(text))
	}
}

func TestQuestionInAConversationRun(t *testing.T) {
	old := chatWaitLimit
	chatWaitLimit = time.Millisecond
	defer func() { chatWaitLimit = old }()
	asked := t.TempDir() + "/asked"
	t.Setenv("AGENTHIVE_TASK_ID", "0123456789abcdef")
	t.Setenv("AGENTHIVE_ASKED_FILE", asked)
	// Runs start without this, but must end also if it's set.
	t.Setenv("AGENTHIVE_SESSION_WAIT", "background")
	reply := `{"id":42,"status":"open"}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte(reply))
	}))
	defer server.Close()
	marked := func(want bool) {
		t.Helper()
		if _, err := os.Stat(asked); (err == nil) != want {
			t.Fatalf("marked as waiting = %v, want %v", err == nil, want)
		}
	}
	out := captureStdout(func() { cmdAsk(chatTestClient(server), []string{"owner", "Which one?"}, false) })
	if !strings.Contains(out, "End this run now") || strings.Contains(out, "--background") {
		t.Fatalf("stdout=%q", out)
	}
	marked(true)
	for _, end := range []string{`{"id":42,"status":"answered","answer":{"text":"this"}}`, `{"id":42,"status":"closed"}`} {
		markAsked(true)
		reply = end
		captureStdout(func() { cmdAnswer(chatTestClient(server), []string{"42"}, false) })
		marked(false)
	}
}

func TestHelpIsNotSentToTheOwner(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("request %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()
	c := chatTestClient(server)
	for name, run := range map[string]func([]string) int{
		"ask":    func(args []string) int { return cmdAsk(c, args, false) },
		"tell":   func(args []string) int { return cmdTell(c, args, false) },
		"answer": func(args []string) int { return cmdAnswer(c, args, false) },
	} {
		for _, help := range []string{"-h", "--help"} {
			for _, args := range [][]string{{help}, {"owner", help}} {
				code := -1
				out := captureStdout(func() { code = run(args) })
				if code != 0 || !strings.HasPrefix(out, "Usage: ah "+name) {
					t.Errorf("%s %v: exit %d, %q", name, args, code, out)
				}
			}
		}
	}
	for name, run := range map[string]func() int{
		"ask":  func() int { return cmdAsk(c, []string{"owner", "--nowait"}, false) },
		"tell": func() int { return cmdTell(c, []string{"owner", "--json-output"}, false) },
	} {
		if code := run(); code != 2 {
			t.Errorf("%s with an unknown option: exit %d", name, code)
		}
	}
}
