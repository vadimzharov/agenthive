package chatclient

import (
	"context"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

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
