package chatclient

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/vadimzharov/agenthive/internal/chatapi"
	"github.com/vadimzharov/agenthive/internal/chatserver"
	"github.com/vadimzharov/agenthive/internal/chatstore"
)

func TestClientServerStoreContract(t *testing.T) {
	store, err := chatstore.Open(filepath.Join(t.TempDir(), "chat.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Shutdown()
	ts := httptest.NewTLSServer(&chatserver.Server{Service: store, Secret: "test-secret"})
	defer ts.Close()
	cert, err := x509.ParseCertificate(ts.Certificate().Raw)
	if err != nil {
		t.Fatal(err)
	}
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Raw})
	client, err := New(ts.URL, "test-secret", ca)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	q, err := client.Ask(ctx, chatapi.NewQuestion{Kind: chatapi.KindQuestion, AgentID: "agent", AgentName: "Agent", Owner: "owner", Text: "question"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = client.AnswerQuestion(ctx, q.ID, chatapi.Answer{Text: "reply", By: "owner", Channel: chatapi.ChannelWeb}); err != nil {
		t.Fatal(err)
	}
	counted, alreadyErr := client.AnswerQuestion(ctx, q.ID, chatapi.Answer{Text: "late", By: "owner", Channel: chatapi.ChannelWeb})
	var ae *alreadyAnswered
	if !errors.As(alreadyErr, &ae) || counted.Answer == nil || counted.Answer.Text != "reply" {
		t.Fatalf("duplicate answer lost winner: question=%+v err=%v", counted, alreadyErr)
	}
	got, err := client.Take(ctx, q.ID, chatapi.Take{AgentID: "agent"})
	if err != nil || got.Answer == nil || got.Answer.Text != "reply" {
		t.Fatalf("got=%+v err=%v", got, err)
	}
	agents, err := client.Agents(ctx)
	if err != nil || len(agents) != 1 {
		t.Fatalf("agents=%+v err=%v", agents, err)
	}
}

func TestClientServerConversationContract(t *testing.T) {
	store, err := chatstore.Open(filepath.Join(t.TempDir(), "chat.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Shutdown()
	if err = store.PutDirectory(context.Background(), []chatapi.DirectoryAgent{{ID: "agent", Name: "Agent", Owner: "owner", State: chatapi.DirectoryRunning}}); err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewTLSServer(&chatserver.Server{Service: store, Secret: "test-secret"})
	defer ts.Close()
	cert, _ := x509.ParseCertificate(ts.Certificate().Raw)
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Raw})
	client, err := New(ts.URL, "test-secret", ca)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err = client.GetConversation(ctx, 999, 0, 0); !errors.Is(err, chatapi.ErrConversationNotFound) {
		t.Fatalf("missing conversation error=%v", err)
	}
	item, err := client.SendMessage(ctx, chatapi.NewMessage{AgentID: "agent", Owner: "owner", By: "owner", Text: "hello"})
	if err != nil {
		t.Fatal(err)
	}
	page, err := client.Threads(ctx, chatapi.ThreadFilter{Owner: "owner"})
	if err != nil || len(page.Recent) != 1 {
		t.Fatalf("page=%+v err=%v", page, err)
	}
	runs, err := client.Runs(ctx, 0)
	if err != nil || len(runs) != 1 {
		t.Fatalf("runs=%+v err=%v", runs, err)
	}
	if err = client.UpdateRun(ctx, runs[0].ID, chatapi.RunUpdate{State: chatapi.RunAccepted}); err != nil {
		t.Fatal(err)
	}
	if err = client.FinishRun(ctx, runs[0].ID, chatapi.RunResult{Outcome: chatapi.RunSucceeded, Handoff: "done", Output: "output"}); err != nil {
		t.Fatal(err)
	}
	info, conversation, output, err := client.GetRun(ctx, runs[0].ID)
	if err != nil || info.ID != runs[0].ID || conversation.ID != item.ConversationID || output != "output" {
		t.Fatalf("run=%+v conversation=%+v output=%q err=%v", info, conversation, output, err)
	}
}

func TestClientTeamServiceContract(t *testing.T) {
	var paths []string
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/v1/chat/stop" {
			_, _ = w.Write([]byte(`{"result":[]}`))
			return
		}
		_, _ = w.Write([]byte(`{"result":{}}`))
	}))
	defer ts.Close()
	cert, err := x509.ParseCertificate(ts.Certificate().Raw)
	if err != nil {
		t.Fatal(err)
	}
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Raw})
	c, err := New(ts.URL, "test-secret", ca)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := c.AskAgent(ctx, chatapi.NewAgentQuestion{}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.PauseConversation(ctx, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := c.ContinueConversation(ctx, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := c.StopConversation(ctx, 1); err != nil {
		t.Fatal(err)
	}
	if err := c.PutTeams(ctx, []chatapi.TeamAgents{{ID: "team"}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	want := []string{"/v1/chat/ask-agent", "/v1/chat/pause", "/v1/chat/continue", "/v1/chat/stop", "/v1/chat/teams"}
	if !reflect.DeepEqual(paths, want) {
		t.Fatalf("paths=%v want=%v", paths, want)
	}
}

type legacyService struct{ chatapi.Service }

func TestConversationClientGetsUnavailableFromOlderService(t *testing.T) {
	store, err := chatstore.Open(filepath.Join(t.TempDir(), "chat.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Shutdown()
	ts := httptest.NewTLSServer(&chatserver.Server{Service: legacyService{Service: store}, Secret: "test-secret"})
	defer ts.Close()
	cert, _ := x509.ParseCertificate(ts.Certificate().Raw)
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Raw})
	client, err := New(ts.URL, "test-secret", ca)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = client.Threads(context.Background(), chatapi.ThreadFilter{Owner: "owner"}); !errors.Is(err, chatapi.ErrUnavailable) {
		t.Fatalf("error=%v", err)
	}
}

func TestRefreshingClientReloadsSecretAfter401(t *testing.T) {
	store, err := chatstore.Open(filepath.Join(t.TempDir(), "chat.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Shutdown()
	expected := "old"
	oldRejected := false
	service := &chatserver.Server{Service: store, Secret: "new"}
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "Bearer old" && !oldRejected {
			oldRejected = true
			expected = "new"
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		service.Secret = expected
		service.ServeHTTP(w, r)
	}))
	defer ts.Close()
	cert, _ := x509.ParseCertificate(ts.Certificate().Raw)
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Raw})
	loads := 0
	client := NewRefreshing(ts.URL, func() (string, []byte, error) {
		loads++
		if loads == 1 {
			return "old", ca, nil
		}
		return "new", ca, nil
	})
	if _, err := client.Ask(context.Background(), chatapi.NewQuestion{Kind: chatapi.KindNote, AgentID: "a", AgentName: "A", Owner: "owner", Text: "hello"}); err != nil {
		t.Fatal(err)
	}
	if !oldRejected || loads < 2 {
		t.Fatalf("old rejected=%v credential loads=%d", oldRejected, loads)
	}
}

func TestLongestConversationPageFitsTheResponse(t *testing.T) {
	d := chatapi.ConversationDetail{}
	for i := 0; i < 200; i++ {
		d.Items = append(d.Items, chatapi.Item{ID: int64(i + 1), Text: strings.Repeat("\x01", chatapi.MaxReplyBytes)})
	}
	b, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	if len(b) >= maxResponse {
		t.Fatalf("%d bytes don't fit %d", len(b), maxResponse)
	}
}
