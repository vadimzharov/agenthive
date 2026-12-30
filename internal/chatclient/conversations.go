package chatclient

import (
	"context"
	"time"

	"github.com/vadimzharov/agenthive/internal/chatapi"
)

func (c *Client) Threads(ctx context.Context, f chatapi.ThreadFilter) (chatapi.ThreadPage, error) {
	var out chatapi.ThreadPage
	err := c.call(ctx, "/v1/chat/threads", payload{ThreadFilter: f}, &out)
	return out, err
}
func (c *Client) SendMessage(ctx context.Context, m chatapi.NewMessage) (chatapi.Item, error) {
	var out chatapi.Item
	err := c.call(ctx, "/v1/chat/send", payload{Message: m}, &out)
	return out, err
}
func (c *Client) GetConversation(ctx context.Context, id, before int64, limit int) (chatapi.ConversationDetail, error) {
	var out chatapi.ConversationDetail
	err := c.call(ctx, "/v1/chat/conversation", payload{ConversationID: id, Before: before, Limit: limit}, &out)
	return out, err
}
func (c *Client) GetItem(ctx context.Context, id int64) (chatapi.Item, chatapi.Conversation, error) {
	var out struct {
		Item         chatapi.Item         `json:"item"`
		Conversation chatapi.Conversation `json:"conversation"`
	}
	err := c.call(ctx, "/v1/chat/item", payload{ItemID: id}, &out)
	return out.Item, out.Conversation, err
}
func (c *Client) CancelMessage(ctx context.Context, id int64) (chatapi.Item, error) {
	var out chatapi.Item
	err := c.call(ctx, "/v1/chat/cancel", payload{ItemID: id}, &out)
	return out, err
}
func (c *Client) Resend(ctx context.Context, id int64) (chatapi.Item, error) {
	var out chatapi.Item
	err := c.call(ctx, "/v1/chat/resend", payload{ItemID: id}, &out)
	return out, err
}
func (c *Client) DeleteConversation(ctx context.Context, id int64) error {
	return c.call(ctx, "/v1/chat/delete", payload{ConversationID: id}, nil)
}
func (c *Client) GetRun(ctx context.Context, id string) (chatapi.RunInfo, chatapi.Conversation, string, error) {
	var out struct {
		Info         chatapi.RunInfo      `json:"info"`
		Conversation chatapi.Conversation `json:"conversation"`
		Output       string               `json:"output"`
	}
	err := c.call(ctx, "/v1/chat/run", payload{RunID: id}, &out)
	return out.Info, out.Conversation, out.Output, err
}
func (c *Client) Runs(ctx context.Context, wait time.Duration) ([]chatapi.Run, error) {
	var out []chatapi.Run
	err := c.call(ctx, "/v1/chat/runs", payload{RunWaitSeconds: int(wait / time.Second)}, &out)
	return out, err
}
func (c *Client) UpdateRun(ctx context.Context, id string, u chatapi.RunUpdate) error {
	return c.call(ctx, "/v1/chat/run-update", payload{RunID: id, RunUpdate: u}, nil)
}
func (c *Client) FinishRun(ctx context.Context, id string, r chatapi.RunResult) error {
	return c.call(ctx, "/v1/chat/run-finish", payload{RunID: id, RunResult: r}, nil)
}
func (c *Client) ActiveRuns(ctx context.Context) ([]chatapi.ActiveRun, error) {
	var out []chatapi.ActiveRun
	err := c.call(ctx, "/v1/chat/active-runs", payload{}, &out)
	return out, err
}
func (c *Client) PutDirectory(ctx context.Context, agents []chatapi.DirectoryAgent) error {
	return c.call(ctx, "/v1/chat/directory", payload{Directory: agents}, nil)
}
func (c *Client) GetConversationSettings(ctx context.Context) (chatapi.ConversationSettings, error) {
	var out chatapi.ConversationSettings
	err := c.call(ctx, "/v1/chat/settings", payload{}, &out)
	return out, err
}
func (c *Client) PutConversationSettings(ctx context.Context, s chatapi.ConversationSettings) error {
	return c.call(ctx, "/v1/chat/settings?write=true", payload{ConversationSettings: s}, nil)
}

var _ chatapi.ConversationService = (*Client)(nil)
