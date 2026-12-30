package telegram

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf16"

	"github.com/vadimzharov/agenthive/internal/chatapi"
	"github.com/vadimzharov/agenthive/internal/chatchannel"
)

type update struct {
	ID            int64     `json:"update_id"`
	Message       *message  `json:"message"`
	EditedMessage *message  `json:"edited_message"`
	Callback      *callback `json:"callback_query"`
}
type message struct {
	ID        int64    `json:"message_id"`
	Text      string   `json:"text"`
	From      user     `json:"from"`
	Chat      chat     `json:"chat"`
	Reply     *message `json:"reply_to_message"`
	Photo     []any    `json:"photo"`
	Voice     any      `json:"voice"`
	Audio     any      `json:"audio"`
	Video     any      `json:"video"`
	Animation any      `json:"animation"`
	Document  any      `json:"document"`
	Sticker   any      `json:"sticker"`
	Contact   any      `json:"contact"`
	Location  any      `json:"location"`
	Venue     any      `json:"venue"`
	Poll      any      `json:"poll"`
	Dice      any      `json:"dice"`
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
	SetTelegramStatus(context.Context, string, string, string) error
	ActivateBot(context.Context, string, string, string, string) (int64, error)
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

// Start launches the single reader. Network errors leave it retrying until Stop.
func (c *Channel) Start(ctx context.Context, callbacks chatchannel.Callbacks) error {
	c.mu.Lock()
	if c.cancel != nil {
		c.mu.Unlock()
		return fmt.Errorf("Telegram reader already started")
	}
	runCtx, cancel := context.WithCancel(ctx)
	c.cancel = cancel
	c.done = make(chan struct{})
	done := c.done
	c.mu.Unlock()
	fingerprint := c.api.TokenFingerprint()
	_ = c.store.SetTelegramStatus(runCtx, "starting", "", fingerprint)
	go c.run(runCtx, callbacks, done)
	return nil
}

func (c *Channel) run(ctx context.Context, callbacks chatchannel.Callbacks, done chan struct{}) {
	defer close(done)
	fingerprint := c.api.TokenFingerprint()
	pause := time.Second
	for ctx.Err() == nil {
		var info bot
		err := c.api.Call(ctx, "getMe", map[string]any{}, &info)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			detail := telegramErrorDetail(err)
			c.setError(detail)
			_ = c.store.SetTelegramStatus(ctx, "error", detail, fingerprint)
			if !sleepContext(ctx, pause) {
				return
			}
			pause = nextPause(pause)
			continue
		}
		offset, err := c.store.ActivateBot(ctx, "telegram", strconv.FormatInt(info.ID, 10), info.Username, fingerprint)
		if err != nil {
			c.setError("Telegram state could not be loaded.")
			_ = c.store.SetTelegramStatus(ctx, "error", "Telegram state could not be loaded.", fingerprint)
			if !sleepContext(ctx, pause) {
				return
			}
			pause = nextPause(pause)
			continue
		}
		c.mu.Lock()
		c.botID = strconv.FormatInt(info.ID, 10)
		c.username = info.Username
		c.mu.Unlock()
		_ = c.api.Call(ctx, "setMyCommands", map[string]any{
			"commands": []map[string]string{
				{"command": "agents", "description": "List your agents"},
				{"command": "to", "description": "Start a conversation with an agent"},
				{"command": "stop", "description": "Unlink Telegram"},
			},
			"scope": map[string]string{"type": "all_private_chats"},
		}, nil)
		c.setError("")
		_ = c.store.SetTelegramStatus(ctx, "connected", "", fingerprint)
		pause = c.poll(ctx, callbacks, offset, info, fingerprint, pause)
	}
}

func (c *Channel) poll(ctx context.Context, callbacks chatchannel.Callbacks, offset int64, info bot, fingerprint string, pause time.Duration) time.Duration {
	for ctx.Err() == nil {
		var updates []update
		err := c.api.Call(ctx, "getUpdates", map[string]any{"offset": offset, "timeout": 25, "allowed_updates": []string{"message", "callback_query"}}, &updates)
		if err != nil {
			if ctx.Err() != nil {
				return pause
			}
			detail := telegramErrorDetail(err)
			c.setError(detail)
			_ = c.store.SetTelegramStatus(ctx, "error", detail, fingerprint)
			if !sleepContext(ctx, pause) {
				return pause
			}
			pause = nextPause(pause)
			continue
		}
		pause = time.Second
		c.setError("")
		_ = c.store.SetTelegramStatus(ctx, "connected", "", fingerprint)
		for _, u := range updates {
			if u.ID < offset {
				continue
			}
			incoming := c.incoming(u, info)
			incoming.Offset = u.ID + 1
			if err := callbacks.Receive(ctx, incoming); err != nil {
				if ctx.Err() != nil {
					return pause
				}
				c.setError("Telegram update could not be saved.")
				_ = c.store.SetTelegramStatus(ctx, "error", "Telegram update could not be saved.", fingerprint)
				if !sleepContext(ctx, pause) {
					return pause
				}
				pause = nextPause(pause)
				break
			}
			offset = u.ID + 1
		}
	}
	return pause
}

func telegramErrorDetail(err error) string {
	if apiErr, ok := err.(*APIError); ok {
		if apiErr.Code == 401 {
			return "Telegram rejected the token."
		}
		if apiErr.Code == 409 {
			return "Another program reads this bot's messages. Give AgentHive a bot of its own."
		}
	}
	return err.Error()
}
func nextPause(pause time.Duration) time.Duration {
	pause *= 2
	if pause > time.Minute {
		return time.Minute
	}
	return pause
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
		out.CallbackQueryID = u.Callback.ID
	}
	if m == nil || m.Chat.Type != "private" {
		return chatchannel.Update{Offset: u.ID + 1, BotID: out.BotID, BotUsername: info.Username}
	}
	if u.Callback != nil {
		if u.Callback.From.IsBot {
			return chatchannel.Update{Offset: u.ID + 1, BotID: out.BotID, BotUsername: info.Username}
		}
		return out
	} else if m.From.IsBot {
		return chatchannel.Update{Offset: u.ID + 1, BotID: out.BotID, BotUsername: info.Username}
	}
	if out.ExternalUserID == "" {
		out.ExternalUserID = strconv.FormatInt(m.From.ID, 10)
		out.DisplayName = displayName(m.From)
	}
	out.Text = m.Text
	out.Unsupported = len(m.Photo) > 0 || m.Voice != nil || m.Audio != nil || m.Video != nil || m.Animation != nil || m.Document != nil || m.Sticker != nil || m.Contact != nil || m.Location != nil || m.Venue != nil || m.Poll != nil || m.Dice != nil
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
	text := truncateUTF16(prefix, q.Text, suffix, 4096)
	id, err := c.sendMessage(ctx, account.ExternalUserID, text)
	if err != nil {
		return "", err
	}
	if err = c.store.BindChannelMessage(ctx, "telegram", q.ID, account.ExternalUserID, id); err != nil {
		return "", err
	}
	return id, nil
}

// SendQuestionFile sends the full text as a separate, independently retryable send.
func (c *Channel) SendQuestionFile(ctx context.Context, account chatchannel.Account, q chatchannel.Question) error {
	return c.api.SendDocument(ctx, account.ExternalUserID, fmt.Sprintf("question-%d.txt", q.ID), []byte(q.Text))
}

// SendNote sends an owner addressed note without a reply instruction.
func (c *Channel) SendNote(ctx context.Context, account chatchannel.Account, n chatchannel.Note) error {
	text := truncateUTF16("", fmt.Sprintf("%s: %s", n.AgentName, n.Text), "", 4096)
	return c.SendNotice(ctx, account, text)
}

// SendNoteMessage returns the Telegram message ID so replies can be classified.
func (c *Channel) SendNoteMessage(ctx context.Context, account chatchannel.Account, n chatchannel.Note) (string, error) {
	text := truncateUTF16("", fmt.Sprintf("%s: %s", n.AgentName, n.Text), "", 4096)
	return c.sendMessage(ctx, account.ExternalUserID, text)
}
func (c *Channel) SendFile(ctx context.Context, account chatchannel.Account, name, text string) error {
	return c.api.SendDocument(ctx, account.ExternalUserID, name, []byte(text))
}

// UpdateQuestion edits the original bot message after another channel answers or dismisses it.
func (c *Channel) UpdateQuestion(ctx context.Context, account chatchannel.Account, q chatchannel.Question, state chatchannel.QuestionState) error {
	id, err := c.store.MessageForQuestion(ctx, "telegram", q.ID, account.ExternalUserID)
	if err != nil {
		return err
	}
	header := fmt.Sprintf("%s asks (question %d):\n\n", q.AgentName, q.ID)
	prefix := truncateUTF16(header, q.Text, "\n\n", 3000)
	line := "\n\nThis question was dismissed in AgentHive."
	if state == chatchannel.QuestionAnswered {
		who := strings.TrimPrefix(q.AnsweredBy, "local:")
		where := q.AnswerChannel
		switch where {
		case chatapi.ChannelWeb:
			where = "AgentHive"
		case chatapi.ChannelTelegram:
			where = "Telegram"
		}
		line = fmt.Sprintf("\n\nAnswered by %s in %s: %s", who, where, q.AnswerText)
	}
	text := truncateUTF16(prefix, line, "", 4096)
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

// SendConversationMessage sends a plain, reply-addressable conversation item.
func (c *Channel) SendConversationMessage(ctx context.Context, account chatchannel.Account, agentName, title, text string) (string, error) {
	prefix := agentName
	if title != "" {
		prefix += " · " + title
	}
	prefix += ":\n\n"
	full := text
	short := truncateUTF16(prefix, full, "", 4096)
	id, err := c.sendMessage(ctx, account.ExternalUserID, short)
	if err != nil {
		return "", err
	}
	if utf16Units(full)+utf16Units(prefix) > 4096 {
		if err = c.SendFile(ctx, account, "conversation.txt", full); err != nil {
			return "", err
		}
	}
	return id, nil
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
	text = truncateUTF16("", text, "", 200)
	return c.api.Call(ctx, "answerCallbackQuery", map[string]any{"callback_query_id": id, "text": text}, nil)
}

var _ chatchannel.QuestionChooser = (*Channel)(nil)
