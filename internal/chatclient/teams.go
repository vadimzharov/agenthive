package chatclient

import (
	"context"
	"time"

	"github.com/vadimzharov/agenthive/internal/chatapi"
)

func (c *Client) AskAgent(ctx context.Context, q chatapi.NewAgentQuestion) (chatapi.AgentQuestion, error) {
	var out chatapi.AgentQuestion
	err := c.call(ctx, "/v1/chat/ask-agent", payload{AgentQuestion: q}, &out)
	return out, err
}

func (c *Client) PauseConversation(ctx context.Context, id int64) (chatapi.Conversation, error) {
	var out chatapi.Conversation
	err := c.call(ctx, "/v1/chat/pause", payload{ConversationID: id}, &out)
	return out, err
}

func (c *Client) ContinueConversation(ctx context.Context, id int64) (chatapi.Conversation, error) {
	var out chatapi.Conversation
	err := c.call(ctx, "/v1/chat/continue", payload{ConversationID: id}, &out)
	return out, err
}

func (c *Client) StopConversation(ctx context.Context, id int64) ([]chatapi.ActiveRun, error) {
	var out []chatapi.ActiveRun
	err := c.call(ctx, "/v1/chat/stop", payload{ConversationID: id}, &out)
	return out, err
}

func (c *Client) PutTeams(ctx context.Context, teams []chatapi.TeamAgents, asOf time.Time) error {
	return c.call(ctx, "/v1/chat/teams", payload{Teams: teams, AsOf: asOf}, nil)
}

var _ chatapi.TeamService = (*Client)(nil)
