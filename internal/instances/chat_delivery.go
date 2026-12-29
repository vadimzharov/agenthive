package instances

import (
	"context"
	"log"
	"sync"
	"time"

	"github.com/vadimzharov/agenthive/internal/chatapi"
)

const chatDeliveryAgentConcurrency = 4
const chatDeliveryDeadline = 45 * time.Second

// ChatDeliveryService is the delivery portion of chatapi.Service. Keeping the
// runner on this small interface makes its lease and scheduling behavior
// testable without a chat server or Kubernetes.
type ChatDeliveryService interface {
	Deliveries(context.Context, time.Duration) ([]chatapi.Question, error)
	Delivered(context.Context, int64, chatapi.DeliveryResult) error
}

// ChatAnswerDeliverer brings one answer to the session that asked it.
type ChatAnswerDeliverer interface {
	DeliverChatAnswer(context.Context, chatapi.Question) chatapi.DeliveryResult
}

// RunChatDeliveries runs until ctx is cancelled. Answers for one agent are
// processed in order, while at most four agents are processed concurrently.
func RunChatDeliveries(ctx context.Context, service ChatDeliveryService, deliverer ChatAnswerDeliverer) {
	if service == nil || deliverer == nil {
		return
	}
	backoff := time.Second
	loggedUnavailable := false
	for ctx.Err() == nil {
		questions, err := service.Deliveries(ctx, chatapi.MaxWait)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			if !loggedUnavailable {
				log.Printf("chat delivery service is unavailable; retrying with backoff")
				loggedUnavailable = true
			}
			timer := time.NewTimer(backoff)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
			backoff *= 2
			if backoff > 30*time.Second {
				backoff = 30 * time.Second
			}
			continue
		}
		backoff = time.Second
		loggedUnavailable = false
		processChatDeliveries(ctx, service, deliverer, questions)
	}
}

func processChatDeliveries(ctx context.Context, service ChatDeliveryService, deliverer ChatAnswerDeliverer, questions []chatapi.Question) {
	leaseDeadline := time.Now().Add(55 * time.Second)
	groups := make(map[string][]chatapi.Question)
	order := make([]string, 0, len(questions))
	for _, q := range questions {
		if _, ok := groups[q.AgentID]; !ok {
			order = append(order, q.AgentID)
		}
		groups[q.AgentID] = append(groups[q.AgentID], q)
	}
	sem := make(chan struct{}, chatDeliveryAgentConcurrency)
	var wg sync.WaitGroup
	for _, agentID := range order {
		if ctx.Err() != nil {
			break
		}
		sem <- struct{}{}
		wg.Add(1)
		go func(agentID string) {
			defer wg.Done()
			defer func() { <-sem }()
			for _, q := range groups[agentID] {
				if ctx.Err() != nil || time.Until(leaseDeadline) < chatDeliveryDeadline {
					return
				}
				deliveryCtx, cancel := context.WithTimeout(ctx, chatDeliveryDeadline)
				result := deliverer.DeliverChatAnswer(deliveryCtx, q)
				cancel()
				if result.State == "" {
					result = chatapi.DeliveryResult{State: chatapi.DeliveryPending, RetryAfterSeconds: 30}
				}
				_ = service.Delivered(ctx, q.ID, result)
			}
		}(agentID)
	}
	wg.Wait()
}
