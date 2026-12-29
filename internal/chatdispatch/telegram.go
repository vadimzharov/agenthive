// Package chatdispatch applies channel events to the shared chat service.
package chatdispatch

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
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
	if u.ExternalUserID != "" && (u.CallbackData != "" || u.Text != "" || u.Unsupported) {
		if err := d.receiveMessage(ctx, u); err != nil {
			return err
		}
	}
	return d.Store.SaveBotState(ctx, "telegram", u.Offset, u.BotID, u.BotUsername)
}

func (d *Telegram) receiveMessage(ctx context.Context, u chatchannel.Update) error {
	account := chatchannel.Account{ExternalUserID: u.ExternalUserID, DisplayName: u.DisplayName}
	code := strings.TrimSpace(u.Text)
	if strings.HasPrefix(code, "/start ") {
		code = strings.TrimSpace(strings.TrimPrefix(code, "/start "))
	}
	if code != "" && !strings.HasPrefix(code, "/") {
		sum := sha256.Sum256([]byte(code))
		owner, previous, err := d.Store.CompleteLink(ctx, chatapi.ChannelTelegram, hex.EncodeToString(sum[:]), u.ExternalUserID, u.DisplayName, d.now())
		if err == nil {
			for _, old := range previous {
				if old.ExternalUserID != u.ExternalUserID {
					_ = d.Channel.Unlink(ctx, chatchannel.Account{ExternalUserID: old.ExternalUserID, DisplayName: old.DisplayName})
				}
			}
			if err = d.Channel.SendLinkConfirmation(ctx, account, owner); err != nil {
				return err
			}
			page, err := d.Store.List(ctx, chatapi.Filter{Owner: owner, Status: chatapi.StatusOpen, Limit: 200})
			if err != nil {
				return err
			}
			for _, q := range page.Questions {
				_, err = d.Channel.SendQuestion(ctx, account, chatchannel.Question{ID: q.ID, AgentName: q.AgentName, Text: q.Text})
				if err != nil {
					return err
				}
			}
			return nil
		}
	}
	link, err := d.Store.Link(ctx, chatapi.ChannelTelegram, u.ExternalUserID)
	if err != nil {
		return nil
	}
	if err = d.Store.SetLinkBlocked(ctx, chatapi.ChannelTelegram, u.ExternalUserID, false); err != nil {
		return err
	}
	if u.Unsupported {
		return d.Channel.SendNotice(ctx, account, "Only text for now.")
	}
	questionID := int64(0)
	answerText := u.Text
	if u.CallbackData != "" {
		if _, err = fmt.Sscan(u.CallbackData, &questionID); err != nil {
			return d.ack(ctx, u.CallbackQueryID, "That choice is not available.")
		}
		answerText, err = d.Store.TakePendingAnswer(ctx, chatapi.ChannelTelegram, u.ExternalUserID)
		if err != nil {
			return d.ack(ctx, u.CallbackQueryID, "That choice expired. Send your answer again.")
		}
	}
	if u.ReplyToMessageID != "" {
		questionID, err = d.Store.QuestionForChannelMessage(ctx, chatapi.ChannelTelegram, u.ExternalUserID, u.ReplyToMessageID)
		if err != nil {
			_ = d.Channel.SendNotice(ctx, account, "That question is not available to this account.")
			return nil
		}
	}
	if questionID == 0 {
		page, e := d.Store.List(ctx, chatapi.Filter{Owner: link.Owner, Status: chatapi.StatusOpen, Limit: 2})
		if e != nil {
			return e
		}
		if len(page.Questions) == 0 {
			return d.Channel.SendNotice(ctx, account, "No question is waiting for you.")
		}
		if len(page.Questions) > 1 {
			if err = d.Store.SavePendingAnswer(ctx, chatapi.ChannelTelegram, u.ExternalUserID, u.Text, d.now().Add(10*time.Minute)); err != nil {
				return err
			}
			choices := make([]chatchannel.QuestionChoice, 0, len(page.Questions))
			for _, open := range page.Questions {
				label := fmt.Sprintf("%d · %s · %s", open.ID, open.AgentName, strings.TrimSpace(open.Text))
				if len(label) > 60 {
					label = label[:60]
				}
				choices = append(choices, chatchannel.QuestionChoice{ID: open.ID, Label: label})
			}
			return d.Channel.SendQuestionChoices(ctx, account, "Which question should get this answer?", choices)
		}
		questionID = page.Questions[0].ID
	}
	q, err := d.Store.Get(ctx, questionID)
	if err != nil || q.Owner != link.Owner || q.Status != chatapi.StatusOpen {
		return d.Channel.SendNotice(ctx, account, "That question is not waiting for this account.")
	}
	q, err = d.Store.AnswerTelegram(ctx, questionID, chatapi.Answer{Text: answerText, By: link.Owner, Channel: chatapi.ChannelTelegram}, u.Offset, u.BotID, u.BotUsername)
	if err == nil {
		if u.CallbackQueryID != "" {
			return d.ack(ctx, u.CallbackQueryID, "Answer sent.")
		}
		return d.Channel.SendNotice(ctx, account, "Answer sent.")
	}
	if already, ok := err.(interface{ Question() chatapi.Question }); ok {
		text := fmt.Sprintf("Question %d was already answered: %s", questionID, already.Question().Answer.Text)
		if u.CallbackQueryID != "" {
			return d.ack(ctx, u.CallbackQueryID, text)
		}
		return d.Channel.SendNotice(ctx, account, text)
	}
	return err
}

func (d *Telegram) ack(ctx context.Context, id, text string) error {
	if id == "" {
		return nil
	}
	return d.Channel.AcknowledgeCallback(ctx, id, text)
}
