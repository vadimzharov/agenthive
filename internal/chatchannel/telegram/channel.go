package telegram

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf16"

	"github.com/vadimzharov/agenthive/internal/chatchannel"
)

type update struct {
	ID            int64     `json:"update_id"`
	Message       *message  `json:"message"`
	EditedMessage *message  `json:"edited_message"`
	Callback      *callback `json:"callback_query"`
}
type message struct {
	ID       int64    `json:"message_id"`
	Text     string   `json:"text"`
	From     user     `json:"from"`
	Chat     chat     `json:"chat"`
	Reply    *message `json:"reply_to_message"`
	Photo    []any    `json:"photo"`
	Voice    any      `json:"voice"`
	Document any      `json:"document"`
}
type user struct {
	ID        int64  `json:"id"`
	IsBot     bool   `json:"is_bot"`
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`
	Username  string `json:"username"`
}
type chat struct {
	ID   int64  `json:"id"`
	Type string `json:"type"`
}
type callback struct {
	ID      string   `json:"id"`
	Data    string   `json:"data"`
	From    user     `json:"from"`
	Message *message `json:"message"`
}
type bot struct {
	ID       int64  `json:"id"`
	Username string `json:"username"`
}

// OffsetStore persists the single-reader cursor and identity of the bot.
type OffsetStore interface {
	BotState(context.Context, string) (int64, string, string, error)
	SaveBotState(context.Context, string, int64, string, string) error
	BindChannelMessage(context.Context, string, int64, string, string) error
	QuestionForChannelMessage(context.Context, string, string, string) (int64, error)
	MessageForQuestion(context.Context, string, int64, string) (string, error)
	SetTelegramStatus(context.Context, string, string) error
	ResetChannelAccounts(context.Context, string) error
}

// Channel polls one bot and sends validated private-chat updates to the dispatcher.
type Channel struct {
	api       *API
	store     OffsetStore
	mu        sync.Mutex
	cancel    context.CancelFunc
	done      chan struct{}
	botID     string
	username  string
	lastError string
}

// NewChannel constructs a Telegram channel with durable update state.
func NewChannel(api *API, store OffsetStore) *Channel { return &Channel{api: api, store: store} }

// Start validates the bot identity and starts the only getUpdates reader.
func (c *Channel) Start(ctx context.Context, callbacks chatchannel.Callbacks) error {
	_ = c.store.SetTelegramStatus(ctx, "starting", "")
	var info bot
	if err := c.api.Call(ctx, "getMe", map[string]any{}, &info); err != nil {
		c.setError(err.Error())
		_ = c.store.SetTelegramStatus(ctx, "error", err.Error())
		return err
	}
	offset, oldBot, _, err := c.store.BotState(ctx, "telegram")
	if err != nil {
		return err
	}
	if oldBot != "" && oldBot != strconv.FormatInt(info.ID, 10) {
		if err = c.store.ResetChannelAccounts(ctx, "telegram"); err != nil {
			return err
		}
		offset = 0
	}
	if err = c.store.SaveBotState(ctx, "telegram", offset, strconv.FormatInt(info.ID, 10), info.Username); err != nil {
		return err
	}
	_ = c.store.SetTelegramStatus(ctx, "connected", "")
	c.mu.Lock()
	if c.cancel != nil {
		c.mu.Unlock()
		return fmt.Errorf("Telegram reader already started")
	}
	runCtx, cancel := context.WithCancel(ctx)
	c.cancel = cancel
	c.done = make(chan struct{})
	c.botID = strconv.FormatInt(info.ID, 10)
	c.username = info.Username
	done := c.done
	c.mu.Unlock()
	go c.poll(runCtx, callbacks, offset, info, done)
	return nil
}

func (c *Channel) poll(ctx context.Context, callbacks chatchannel.Callbacks, offset int64, info bot, done chan struct{}) {
	defer close(done)
	pause := time.Second
	for ctx.Err() == nil {
		var updates []update
		err := c.api.Call(ctx, "getUpdates", map[string]any{"offset": offset, "timeout": 25, "allowed_updates": []string{"message", "callback_query"}}, &updates)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			detail := err.Error()
			if apiErr, ok := err.(*APIError); ok && apiErr.Code == 401 {
				detail = "Telegram rejected the token."
			}
			if apiErr, ok := err.(*APIError); ok && apiErr.Code == 409 {
				detail = "Another program reads this bot's messages. Give AgentHive a bot of its own."
			}
			c.setError(detail)
			_ = c.store.SetTelegramStatus(ctx, "error", detail)
			if !sleepContext(ctx, pause) {
				return
			}
			pause *= 2
			if pause > time.Minute {
				pause = time.Minute
			}
			continue
		}
		pause = time.Second
		c.setError("")
		for _, u := range updates {
			if u.ID < offset {
				continue
			}
			incoming := c.incoming(u, info)
			incoming.Offset = u.ID + 1
			if err := callbacks.Receive(ctx, incoming); err != nil {
				c.setError(err.Error())
				break
			}
			offset = u.ID + 1
		}
	}
}

func (c *Channel) incoming(u update, info bot) chatchannel.Update {
	out := chatchannel.Update{BotID: strconv.FormatInt(info.ID, 10), BotUsername: info.Username, Offset: u.ID + 1}
	if u.EditedMessage != nil {
		return out
	}
	var m *message
	if u.Message != nil {
		m = u.Message
	}
	if u.Callback != nil {
		m = u.Callback.Message
		out.ExternalUserID = strconv.FormatInt(u.Callback.From.ID, 10)
		out.DisplayName = displayName(u.Callback.From)
		out.CallbackData = u.Callback.Data
	}
	if m == nil || m.Chat.Type != "private" {
		return chatchannel.Update{Offset: u.ID + 1, BotID: out.BotID, BotUsername: info.Username}
	}
	if u.Callback != nil {
		if u.Callback.From.IsBot {
			return chatchannel.Update{Offset: u.ID + 1, BotID: out.BotID, BotUsername: info.Username}
		}
	} else if m.From.IsBot {
		return chatchannel.Update{Offset: u.ID + 1, BotID: out.BotID, BotUsername: info.Username}
	}
	if out.ExternalUserID == "" {
		out.ExternalUserID = strconv.FormatInt(m.From.ID, 10)
		out.DisplayName = displayName(m.From)
	}
	out.Text = m.Text
	out.Unsupported = len(m.Photo) > 0 || m.Voice != nil || m.Document != nil
	if m.Reply != nil {
		out.ReplyToMessageID = strconv.FormatInt(m.Reply.ID, 10)
	}
	return out
}

func displayName(u user) string {
	if u.Username != "" {
		return "@" + u.Username
	}
	n := strings.TrimSpace(u.FirstName + " " + u.LastName)
	if n == "" {
		return strconv.FormatInt(u.ID, 10)
	}
	return n
}
func sleepContext(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}
func (c *Channel) setError(err string) { c.mu.Lock(); c.lastError = err; c.mu.Unlock() }

// Stop cancels the reader and waits for its long poll to return.
func (c *Channel) Stop(ctx context.Context) error {
	c.mu.Lock()
	cancel, done := c.cancel, c.done
	c.cancel = nil
	c.mu.Unlock()
	if cancel == nil {
		return nil
	}
	cancel()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Status returns the current bot identity and the last sanitized transport error.
func (c *Channel) Status() (string, string, string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.botID, c.username, c.lastError
}

func (c *Channel) sendMessage(ctx context.Context, externalID, text string) (string, error) {
	var sent message
	err := c.api.Call(ctx, "sendMessage", map[string]any{"chat_id": externalID, "text": text}, &sent)
	if err != nil {
		return "", err
	}
	return strconv.FormatInt(sent.ID, 10), nil
}

// SendQuestion posts a reply-addressable question and stores its Telegram ID.
func (c *Channel) SendQuestion(ctx context.Context, account chatchannel.Account, q chatchannel.Question) (string, error) {
	prefix := fmt.Sprintf("%s asks (question %d):\n\n", q.AgentName, q.ID)
	suffix := "\n\nReply to this message to answer."
	text := prefix + q.Text + suffix
	var file []byte
	if utf16Units(text) > 4096 {
		file = []byte(q.Text)
		text = truncateUTF16(prefix, q.Text, suffix, 4096)
	}
	messageID, err := c.sendMessage(ctx, account.ExternalUserID, text)
	if err != nil {
		return "", err
	}
	if err = c.store.BindChannelMessage(ctx, "telegram", q.ID, account.ExternalUserID, messageID); err != nil {
		return "", err
	}
	if file != nil {
		if err = c.api.SendDocument(ctx, account.ExternalUserID, fmt.Sprintf("question-%d.txt", q.ID), file); err != nil {
			return messageID, err
		}
	}
	return messageID, nil
}

// SendNote sends an owner addressed note without a reply instruction.
func (c *Channel) SendNote(ctx context.Context, account chatchannel.Account, n chatchannel.Note) error {
	text := fmt.Sprintf("%s: %s", n.AgentName, n.Text)
	if utf16Units(text) > 4096 {
		_, err := c.sendMessage(ctx, account.ExternalUserID, truncateUTF16("", text, "", 4096))
		if err != nil {
			return err
		}
		return c.api.SendDocument(ctx, account.ExternalUserID, "note.txt", []byte(n.Text))
	}
	_, err := c.sendMessage(ctx, account.ExternalUserID, text)
	return err
}

// UpdateQuestion edits the original bot message after another channel answers or dismisses it.
func (c *Channel) UpdateQuestion(ctx context.Context, account chatchannel.Account, questionID int64, state chatchannel.QuestionState) error {
	messageID, err := c.store.QuestionForChannelMessage(ctx, "telegram", account.ExternalUserID, "0")
	if err == nil {
		_ = messageID
	}
	// Message IDs are resolved by question for this account through the mapping.
	id, err := c.store.MessageForQuestion(ctx, "telegram", questionID, account.ExternalUserID)
	if err != nil {
		return err
	}
	text := "This question was answered in AgentHive."
	if state == chatchannel.QuestionDismissed {
		text = "This question was dismissed in AgentHive."
	}
	return c.api.Call(ctx, "editMessageText", map[string]any{"chat_id": account.ExternalUserID, "message_id": id, "text": text}, nil)
}

func (c *Channel) BotUsername(context.Context) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.username == "" {
		return "", fmt.Errorf("Telegram bot is not connected")
	}
	return c.username, nil
}
func (c *Channel) SendLinkCode(ctx context.Context, account chatchannel.Account, code string, _ time.Time) error {
	username, err := c.BotUsername(ctx)
	if err != nil {
		return err
	}
	_, err = c.sendMessage(ctx, account.ExternalUserID, "Open https://t.me/"+username+"?start="+code+" to link this account.")
	return err
}
func (c *Channel) SendLinkConfirmation(ctx context.Context, account chatchannel.Account, owner string) error {
	_, err := c.sendMessage(ctx, account.ExternalUserID, "Linked to AgentHive user "+owner+". This account can now answer that user's agents.")
	return err
}
func (c *Channel) Unlink(ctx context.Context, account chatchannel.Account) error {
	_, err := c.sendMessage(ctx, account.ExternalUserID, "Your Telegram account was unlinked from AgentHive.")
	return err
}

func utf16Units(s string) int { return len(utf16.Encode([]rune(s))) }
func truncateUTF16(prefix, text, suffix string, limit int) string {
	budget := limit - utf16Units(prefix) - utf16Units(suffix)
	if budget < 0 {
		return ""
	}
	var b strings.Builder
	used := 0
	for _, r := range text {
		n := len(utf16.Encode([]rune{r}))
		if used+n > budget {
			break
		}
		b.WriteRune(r)
		used += n
	}
	return prefix + b.String() + suffix
}

var _ chatchannel.Linker = (*Channel)(nil)

// SendNotice sends a plain text status message to a private account.
func (c *Channel) SendNotice(ctx context.Context, account chatchannel.Account, text string) error {
	_, err := c.sendMessage(ctx, account.ExternalUserID, text)
	return err
}

// SendQuestionChoices presents owner-scoped buttons for an ambiguous answer.
func (c *Channel) SendQuestionChoices(ctx context.Context, account chatchannel.Account, text string, choices []chatchannel.QuestionChoice) error {
	buttons := make([][]map[string]string, 0, len(choices))
	for _, choice := range choices {
		buttons = append(buttons, []map[string]string{{"text": choice.Label, "callback_data": strconv.FormatInt(choice.ID, 10)}})
	}
	var sent message
	return c.api.Call(ctx, "sendMessage", map[string]any{"chat_id": account.ExternalUserID, "text": text, "reply_markup": map[string]any{"inline_keyboard": buttons}}, &sent)
}

// AcknowledgeCallback closes the Telegram button spinner with a short result.
func (c *Channel) AcknowledgeCallback(ctx context.Context, id, text string) error {
	return c.api.Call(ctx, "answerCallbackQuery", map[string]any{"callback_query_id": id, "text": text}, nil)
}

var _ chatchannel.QuestionChooser = (*Channel)(nil)
