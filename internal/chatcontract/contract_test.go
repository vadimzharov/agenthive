package chatcontract

import (
	"context"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/vadimzharov/agenthive/internal/chatapi"
	"github.com/vadimzharov/agenthive/internal/chatclient"
	"github.com/vadimzharov/agenthive/internal/chatserver"
	"github.com/vadimzharov/agenthive/internal/chatstore"
)

func serviceCases(t *testing.T, run func(*testing.T, chatapi.Service)) {
	t.Helper()
	t.Run("store", func(t *testing.T) {
		s, err := chatstore.Open(filepath.Join(t.TempDir(), "db"), nil)
		if err != nil {
			t.Fatal(err)
		}
		defer s.Shutdown()
		run(t, s)
	})
	t.Run("https", func(t *testing.T) {
		s, err := chatstore.Open(filepath.Join(t.TempDir(), "db"), nil)
		if err != nil {
			t.Fatal(err)
		}
		defer s.Shutdown()
		ts := httptest.NewTLSServer(&chatserver.Server{Service: s, Secret: "contract-secret"})
		defer ts.Close()
		cert, err := x509.ParseCertificate(ts.Certificate().Raw)
		if err != nil {
			t.Fatal(err)
		}
		client, err := chatclient.New(ts.URL, "contract-secret", pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Raw}))
		if err != nil {
			t.Fatal(err)
		}
		run(t, client)
	})
}
func newQ(agent, text string) chatapi.NewQuestion {
	return chatapi.NewQuestion{Kind: chatapi.KindQuestion, AgentID: agent, AgentName: agent, Owner: "owner", Text: text}
}
func TestContractConcurrentAnswersAndAgentIsolation(t *testing.T) {
	serviceCases(t, func(t *testing.T, s chatapi.Service) {
		ctx := context.Background()
		q, err := s.Ask(ctx, newQ("agent-a", "question"))
		if err != nil {
			t.Fatal(err)
		}
		if _, err = s.Take(ctx, q.ID, chatapi.Take{AgentID: "agent-b"}); !errors.Is(err, chatapi.ErrNotFound) {
			t.Fatalf("other agent Take: %v", err)
		}
		var wg sync.WaitGroup
		errs := make(chan error, 2)
		for _, answer := range []string{"first", "second"} {
			wg.Add(1)
			go func(text string) {
				defer wg.Done()
				_, e := s.AnswerQuestion(ctx, q.ID, chatapi.Answer{Text: text, By: "owner", Channel: chatapi.ChannelWeb})
				errs <- e
			}(answer)
		}
		wg.Wait()
		close(errs)
		success, duplicate := 0, 0
		for e := range errs {
			if e == nil {
				success++
			} else if errors.Is(e, chatapi.ErrAlreadyAnswered) {
				duplicate++
			} else {
				t.Errorf("answer error: %v", e)
			}
		}
		if success != 1 || duplicate != 1 {
			t.Fatalf("answers success=%d duplicate=%d", success, duplicate)
		}
		got, err := s.Get(ctx, q.ID)
		if err != nil || got.Answer == nil {
			t.Fatalf("winning answer missing: %+v %v", got, err)
		}
	})
}
func TestContractPagingAndLimits(t *testing.T) {
	serviceCases(t, func(t *testing.T, s chatapi.Service) {
		ctx := context.Background()
		for i := 0; i < chatapi.MaxOpenQuestions; i++ {
			if _, err := s.Ask(ctx, newQ("agent-a", fmt.Sprintf("question-%d", i))); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := s.Ask(ctx, newQ("agent-a", "over-limit")); !errors.Is(err, chatapi.ErrTooManyOpen) {
			t.Fatalf("open limit error=%v", err)
		}
		p, err := s.List(ctx, chatapi.Filter{Owner: "owner", Limit: 7})
		if err != nil || len(p.Questions) != 7 || !p.More {
			t.Fatalf("page=%+v err=%v", p, err)
		}
		next, err := s.List(ctx, chatapi.Filter{Owner: "owner", Limit: 7, Before: p.Questions[len(p.Questions)-1].ID})
		if err != nil || len(next.Questions) != 7 || next.Questions[0].ID >= p.Questions[len(p.Questions)-1].ID {
			t.Fatalf("next page=%+v err=%v", next, err)
		}
	})
}

func TestContractAnswerRacingWithPark(t *testing.T) {
	serviceCases(t, func(t *testing.T, s chatapi.Service) {
		ctx := context.Background()
		for i := 0; i < 5; i++ {
			q, err := s.Ask(ctx, newQ("agent-a", fmt.Sprintf("race-%d", i)))
			if err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func(id int64) {
				_, e := s.Take(ctx, id, chatapi.Take{AgentID: "agent-a", WaitSeconds: 1, Park: true})
				done <- e
			}(q.ID)
			deadline := time.Now().Add(time.Second)
			for {
				got, e := s.Get(ctx, q.ID)
				if e != nil {
					t.Fatal(e)
				}
				if got.Waiting {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("Take did not become a live waiter")
				}
				time.Sleep(time.Millisecond)
			}
			if _, err = s.AnswerQuestion(ctx, q.ID, chatapi.Answer{Text: "reply", By: "owner", Channel: chatapi.ChannelWeb}); err != nil {
				t.Fatal(err)
			}
			if err = <-done; err != nil {
				t.Fatal(err)
			}
			got, err := s.Get(ctx, q.ID)
			if err != nil || got.Answer == nil || got.Answer.Text != "reply" {
				t.Fatalf("raced answer lost: %+v %v", got, err)
			}
			deliveries, err := s.Deliveries(ctx, 0)
			if err != nil {
				t.Fatal(err)
			}
			for _, d := range deliveries {
				if d.ID == q.ID {
					t.Fatal("answer offered after Take delivered it")
				}
			}
		}
	})
}
func TestContractQuestionRateLimit(t *testing.T) {
	serviceCases(t, func(t *testing.T, s chatapi.Service) {
		ctx := context.Background()
		for i := 0; i < chatapi.MaxQuestionsPerHour; i++ {
			_, err := s.Ask(ctx, chatapi.NewQuestion{Kind: chatapi.KindNote, AgentID: "agent-a", AgentName: "A", Owner: "owner", Text: fmt.Sprintf("note-%d", i)})
			if err != nil {
				t.Fatalf("note %d: %v", i, err)
			}
		}
		_, err := s.Ask(ctx, chatapi.NewQuestion{Kind: chatapi.KindNote, AgentID: "agent-a", AgentName: "A", Owner: "owner", Text: "over-limit"})
		if !errors.Is(err, chatapi.ErrTooManyPerHour) {
			t.Fatalf("rate limit error=%v", err)
		}
	})
}

func TestContractTextAndSettingsLimits(t *testing.T) {
	serviceCases(t, func(t *testing.T, s chatapi.Service) {
		ctx := context.Background()
		q := chatapi.NewQuestion{Kind: chatapi.KindNote, AgentID: "agent", AgentName: "Agent", Owner: "owner", Text: strings.Repeat("x", chatapi.MaxTextBytes+1)}
		if _, err := s.Ask(ctx, q); !errors.Is(err, chatapi.ErrInvalid) {
			t.Fatalf("text limit error=%v", err)
		}
		for _, days := range []int{0, 3651} {
			if err := s.PutSettings(ctx, chatapi.Settings{HistoryDays: days}); !errors.Is(err, chatapi.ErrInvalid) {
				t.Errorf("historyDays %d error=%v", days, err)
			}
		}
	})
}
