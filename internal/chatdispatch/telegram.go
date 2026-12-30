// Package chatdispatch applies channel events to the shared chat service.
package chatdispatch

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/vadimzharov/agenthive/internal/chatapi"
	"github.com/vadimzharov/agenthive/internal/chatchannel"
	"github.com/vadimzharov/agenthive/internal/chatchannel/telegram"
	"github.com/vadimzharov/agenthive/internal/chatstore"
)

// Telegram routes verified private updates to links and owner questions.
type Telegram struct {
	Store   *chatstore.Store
	Channel *telegram.Channel
	Now     func() time.Time
}

func (d *Telegram) now() time.Time {
	if d.Now != nil {
		return d.Now().UTC()
	}
	return time.Now().UTC()
}

// Receive handles one Telegram update, then durably advances the poll cursor.
func (d *Telegram) Receive(ctx context.Context, u chatchannel.Update) error {
	code := strings.TrimSpace(u.Text)
	if strings.HasPrefix(code, "/start ") {
		code = strings.TrimSpace(strings.TrimPrefix(code, "/start "))
	}
	codeAttempt := code != "" && !strings.HasPrefix(code, "/") && len(code) == 10 && strings.Trim(code, "23456789ABCDEFGHJKLMNPQRSTUVWXYZ") == ""
	codeHash := ""
	if codeAttempt {
		if codeHash == "" {
			sum := sha256.Sum256([]byte(code))
			codeHash = hex.EncodeToString(sum[:])
		}
	}
	return d.Store.ProcessTelegramUpdate(ctx, chatstore.TelegramInbound{
		ExternalUserID: u.ExternalUserID, DisplayName: u.DisplayName, Text: u.Text,
		ReplyToMessageID: u.ReplyToMessageID, CallbackData: u.CallbackData,
		CallbackQueryID: u.CallbackQueryID, Unsupported: u.Unsupported,
		CodeAttempt: codeAttempt, CodeHash: codeHash, Offset: u.Offset,
		BotID: u.BotID, BotUsername: u.BotUsername,
	})
}

// RunOutbound retries durable channel sends until cancellation.
func (d *Telegram) RunOutbound(ctx context.Context) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		messages, err := d.Store.DueChannelMessages(ctx, d.now(), 50)
		if err != nil {
			continue
		}
		for _, m := range messages {
			if ctx.Err() != nil {
				return
			}
			d.deliver(ctx, m)
		}
	}
}

func (d *Telegram) deliver(ctx context.Context, m chatstore.OutboxMessage) {
	var link chatstore.ChannelLink
	var err error
	if m.ExternalUserID != "" {
		link, err = d.Store.Link(ctx, m.Channel, m.ExternalUserID)
		if (err != nil || (m.Owner != "" && link.Owner != m.Owner)) && m.Owner != "" {
			_ = d.Store.FinishChannelMessage(ctx, m.ID, m.Payload, nil)
			return
		}
		if err != nil {
			link.ExternalUserID = m.ExternalUserID
			err = nil
		}
	} else {
		link, err = d.Store.Link(ctx, m.Channel, externalIDForOwner(ctx, d.Store, m.Owner))
		if err != nil {
			_ = d.Store.FinishChannelMessage(ctx, m.ID, m.Payload, nil)
			return
		}
	}
	account := chatchannel.Account{ExternalUserID: link.ExternalUserID, DisplayName: link.DisplayName}
	if m.Kind == "question" || m.Kind == "question_file" {
		current, getErr := d.Store.Get(ctx, m.QuestionID.Int64)
		if errors.Is(getErr, chatapi.ErrNotFound) || (getErr == nil && current.Status != chatapi.StatusOpen) {
			_ = d.Store.FinishChannelMessage(ctx, m.ID, m.Payload, nil)
			return
		}
		if getErr != nil {
			err = getErr
		}
	}
	if err != nil {
		d.retryOutbound(ctx, m, err, link)
		return
	}
	switch m.Kind {
	case "question", "note":
		var payload struct {
			ID        int64  `json:"id"`
			AgentName string `json:"agentName"`
			Text      string `json:"text"`
		}
		if err = json.Unmarshal([]byte(m.Payload), &payload); err != nil {
			_ = d.Store.FinishChannelMessage(ctx, m.ID, m.Payload, nil)
			return
		}
		if m.Kind == "note" {
			var messageID string
			messageID, err = d.Channel.SendNoteMessage(ctx, account, chatchannel.Note{AgentName: payload.AgentName, Text: payload.Text})
			if err == nil {
				err = d.Store.BindChannelMessage(ctx, "telegram", payload.ID, link.ExternalUserID, messageID)
			}
		} else {
			_, err = d.Channel.SendQuestion(ctx, account, chatchannel.Question{ID: payload.ID, AgentName: payload.AgentName, Text: payload.Text})
		}
	case "delivery_failure":
		err = d.Channel.SendNote(ctx, account, chatchannel.Note{AgentName: "AgentHive", Text: m.Payload})
	case "question_file":
		err = d.Channel.SendQuestionFile(ctx, account, chatchannel.Question{ID: m.QuestionID.Int64, Text: m.Payload})
	case "note_file":
		err = d.Channel.SendFile(ctx, account, fmt.Sprintf("note-%d.txt", m.QuestionID.Int64), m.Payload)
	case "question_state":
		state := chatchannel.QuestionAnswered
		if m.Payload == string(chatapi.StatusClosed) {
			state = chatchannel.QuestionDismissed
		}
		current, e := d.Store.Get(ctx, m.QuestionID.Int64)
		if e != nil {
			err = e
			break
		}
		question := chatchannel.Question{ID: current.ID, AgentName: current.AgentName, Text: current.Text}
		if current.Answer != nil {
			question.AnswerText = current.Answer.Text
			question.AnsweredBy = current.Answer.By
			question.AnswerChannel = current.Answer.Channel
		}
		err = d.Channel.UpdateQuestion(ctx, account, question, state)
	case "direct_notice":
		err = d.Channel.SendNotice(ctx, account, m.Payload)
	case "conversation_confirmation", "conversation_reply", "conversation_failure":
		var payload struct {
			ConversationID int64  `json:"conversationId"`
			AgentName      string `json:"agentName"`
			Title          string `json:"title"`
			Text           string `json:"text"`
			Kind           string `json:"kind"`
		}
		if err = json.Unmarshal([]byte(m.Payload), &payload); err == nil {
			var messageID string
			messageID, err = d.Channel.SendConversationMessage(ctx, account, payload.AgentName, payload.Title, payload.Text)
			if err == nil {
				kind := payload.Kind
				if kind == "" {
					kind = m.Kind
				}
				err = d.Store.BindConversationChannelMessage(ctx, "telegram", m.Owner, link.ExternalUserID, messageID, payload.ConversationID, kind, 0, d.now())
			}
		}
	case "callback_ack":
		var payload struct {
			ID   string `json:"id"`
			Text string `json:"text"`
		}
		if err = json.Unmarshal([]byte(m.Payload), &payload); err == nil {
			err = d.Channel.AcknowledgeCallback(ctx, payload.ID, payload.Text)
		}
	case "question_choices":
		var payload struct {
			Text    string `json:"text"`
			Choices []struct {
				ID    int64  `json:"id"`
				Label string `json:"label"`
			} `json:"choices"`
		}
		if err = json.Unmarshal([]byte(m.Payload), &payload); err == nil {
			choices := make([]chatchannel.QuestionChoice, 0, len(payload.Choices))
			for _, item := range payload.Choices {
				choices = append(choices, chatchannel.QuestionChoice{ID: item.ID, Label: item.Label})
			}
			err = d.Channel.SendQuestionChoices(ctx, account, payload.Text, choices)
		}
	default:
		err = chatapi.ErrInvalid
	}
	if err == nil {
		_ = d.Store.FinishChannelMessage(ctx, m.ID, m.Payload, nil)
		return
	}
	if errors.Is(err, chatapi.ErrNotFound) {
		_ = d.Store.FinishChannelMessage(ctx, m.ID, m.Payload, nil)
		return
	}
	d.retryOutbound(ctx, m, err, link)
}

func (d *Telegram) retryOutbound(ctx context.Context, m chatstore.OutboxMessage, err error, link chatstore.ChannelLink) {
	var apiErr *telegram.APIError
	if errors.As(err, &apiErr) && apiErr.Code == 400 {
		_ = d.Store.FinishChannelMessage(ctx, m.ID, m.Payload, nil)
		return
	}
	if errors.As(err, &apiErr) && apiErr.Code == 403 {
		if m.Owner == "" {
			_ = d.Store.FinishChannelMessage(ctx, m.ID, m.Payload, nil)
			return
		}
		_ = d.Store.SetLinkBlocked(ctx, m.Channel, link.ExternalUserID, true)
		return
	}
	if !(errors.As(err, &apiErr) && apiErr.Code == 429) && !m.CreatedAt.IsZero() && d.now().Sub(m.CreatedAt) >= 24*time.Hour {
		_ = d.Store.FinishChannelMessage(ctx, m.ID, m.Payload, nil)
		return
	}
	delay := time.Second * time.Duration(1<<min(m.Attempts, 6))
	if delay > time.Minute {
		delay = time.Minute
	}
	if errors.As(err, &apiErr) && apiErr.Code == 429 && apiErr.RetryAfter > 0 {
		delay = time.Duration(apiErr.RetryAfter) * time.Second
	}
	next := d.now().Add(delay)
	_ = d.Store.FinishChannelMessage(ctx, m.ID, m.Payload, &next)
}

func externalIDForOwner(ctx context.Context, s *chatstore.Store, owner string) string {
	links, err := s.Links(ctx, owner)
	if err != nil {
		return ""
	}
	for _, l := range links {
		if l.Channel == chatapi.ChannelTelegram {
			return l.ExternalUserID
		}
	}
	return ""
}
