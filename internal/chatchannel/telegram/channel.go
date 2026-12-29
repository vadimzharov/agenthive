package telegram

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/vadimzharov/agenthive/internal/chatchannel"
)

type update struct {
	ID            int64     `json:"update_id"`
	Message       *message  `json:"message"`
	EditedMessage *message  `json:"edited_message"`
	Callback      *callback `json:"callback_query"`
}
type message struct {
	ID    int64    `json:"message_id"`
	Text  string   `json:"text"`
	From  user     `json:"from"`
	Chat  chat     `json:"chat"`
	Reply *message `json:"reply_to_message"`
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
	BotState(context.Context, string) (int64, string, error)
	SaveBotState(context.Context, string, int64, string) error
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
	var info bot
	if err := c.api.Call(ctx, "getMe", map[string]any{}, &info); err != nil {
		c.setError(err.Error())
		return err
	}
	offset, oldBot, err := c.store.BotState(ctx, "telegram")
	if err != nil {
		return err
	}
	if oldBot != "" && oldBot != strconv.FormatInt(info.ID, 10) {
		offset = 0
	}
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
			c.setError(err.Error())
			if apiErr, ok := err.(*APIError); ok && apiErr.Code == 401 {
				c.setError("Telegram rejected the token.")
			}
			if apiErr, ok := err.(*APIError); ok && apiErr.Code == 409 {
				c.setError("Another program reads this bot's messages. Give AgentHive a bot of its own.")
			}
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
	out := chatchannel.Update{BotID: strconv.FormatInt(info.ID, 10), Offset: u.ID + 1}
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
	if m == nil || m.Chat.Type != "private" || m.From.IsBot {
		return chatchannel.Update{Offset: u.ID + 1, BotID: out.BotID}
	}
	if out.ExternalUserID == "" {
		out.ExternalUserID = strconv.FormatInt(m.From.ID, 10)
		out.DisplayName = displayName(m.From)
	}
	out.Text = m.Text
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
