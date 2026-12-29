package instances

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/vadimzharov/agenthive/internal/chatapi"
)

type deliveryTestService struct {
	mu      sync.Mutex
	results map[int64]chatapi.DeliveryResult
}

func (s *deliveryTestService) Deliveries(context.Context, time.Duration) ([]chatapi.Question, error) {
	return nil, nil
}
func (s *deliveryTestService) Delivered(_ context.Context, id int64, result chatapi.DeliveryResult) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.results == nil {
		s.results = map[int64]chatapi.DeliveryResult{}
	}
	s.results[id] = result
	return nil
}

type orderedDeliveryTestHandler struct {
	starts  chan int64
	release chan struct{}
}

func (h orderedDeliveryTestHandler) DeliverChatAnswer(_ context.Context, q chatapi.Question) chatapi.DeliveryResult {
	h.starts <- q.ID
	<-h.release
	return chatapi.DeliveryResult{State: chatapi.DeliveryDelivered}
}

func TestProcessChatDeliveriesLimitsAgentsAndSerializesEachAgent(t *testing.T) {
	questions := []chatapi.Question{
		{ID: 1, AgentID: "a"}, {ID: 2, AgentID: "a"},
		{ID: 3, AgentID: "b"}, {ID: 4, AgentID: "c"},
		{ID: 5, AgentID: "d"}, {ID: 6, AgentID: "e"},
	}
	service := &deliveryTestService{}
	handler := orderedDeliveryTestHandler{starts: make(chan int64, len(questions)), release: make(chan struct{}, len(questions))}
	done := make(chan struct{})
	go func() {
		processChatDeliveries(context.Background(), service, handler, questions)
		close(done)
	}()
	initial := map[int64]bool{}
	for i := 0; i < chatDeliveryAgentConcurrency; i++ {
		initial[<-handler.starts] = true
	}
	if initial[2] {
		t.Fatalf("same-agent questions started together: %v", initial)
	}
	select {
	case id := <-handler.starts:
		t.Fatalf("started fifth agent before a slot freed: question %d", id)
	case <-time.After(30 * time.Millisecond):
	}
	for i := 0; i < len(questions); i++ {
		handler.release <- struct{}{}
	}
	for i := 0; i < len(questions)-chatDeliveryAgentConcurrency; i++ {
		<-handler.starts
	}
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("delivery workers did not finish")
	}
	service.mu.Lock()
	defer service.mu.Unlock()
	if len(service.results) != len(questions) || service.results[1].State != chatapi.DeliveryDelivered || service.results[2].State != chatapi.DeliveryDelivered {
		t.Fatalf("delivery reports = %#v", service.results)
	}
}
