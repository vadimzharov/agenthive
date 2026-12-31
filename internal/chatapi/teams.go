package chatapi

import (
	"context"
	"errors"
	"time"
)

// Agents of the same team can ask each other (#1336). A question to an agent
// is a Question like one to the owner: it has the same number, delivery and
// parking. Instead of a person, another agent answers it: the question is also
// a message in a conversation between the two agents, it starts a run of the
// agent that is asked, and the reply of that run is the answer.
//
// A conversation between two agents has messages in both directions. Each
// agent has its own session in it. AgentHive decides who may ask whom, the
// chat service keeps count and pauses. See docs/design/messaging.md.

const (
	// DefaultMessagesBetweenAgents is how many messages two agents may send
	// each other without the owner. An admin can change it.
	DefaultMessagesBetweenAgents = 20
	// ChannelAgent is the channel of what an agent wrote. By is its ID.
	ChannelAgent = "agent"
)

const (
	// ThreadAskingAgent: an agent waits for the reply of another agent.
	ThreadAskingAgent ThreadState = "asking-agent"
	// ThreadPaused: a message waits because the two agents are paused. It's
	// for the owner to decide, so it's in ThreadPage.Waiting and in the count
	// of open questions.
	ThreadPaused ThreadState = "paused"
)

// Peer is an agent as its team knows it.
type Peer struct {
	AgentID   string `json:"agentId"`
	AgentName string `json:"agentName"`
	Role      string `json:"role"`
}

// Between is what a conversation between two agents has in addition. Nil for a
// conversation with the owner. The conversation's own AgentID and AgentName
// are those of To.
type Between struct {
	TeamID   string `json:"teamId"`
	TeamName string `json:"teamName"`
	// From started the conversation, To was asked first.
	From Peer `json:"from"`
	To   Peer `json:"to"`
	// FromConversationID is the conversation in which From asked, if it was
	// one. Its session is From's session here, so that From knows the work
	// when To asks something back.
	FromConversationID int64 `json:"fromConversationId,omitempty"`
	// Messages counts what the two agents sent each other, questions and
	// replies in all their conversations, since the owner last continued them.
	Messages int `json:"messages"`
	// Limit is the number of messages at which they are paused.
	Limit int `json:"limit"`
	// Paused holds new messages between the two agents, in all their
	// conversations. A run that is active goes on.
	Paused bool `json:"paused"`
	// PausedByOwner tells the owner's Pause from the limit.
	PausedByOwner bool `json:"pausedByOwner,omitempty"`
	// ClosedAt is set once nobody can go on with this conversation.
	// ClosedReason is a sentence for the owner.
	ClosedAt     *time.Time `json:"closedAt,omitempty"`
	ClosedReason string     `json:"closedReason,omitempty"`
}

// NewAgentQuestion is what AgentHive sends for `ah ask <role>`. It has checked
// that both agents are in the team and belong to Owner.
type NewAgentQuestion struct {
	From     Peer   `json:"from"`
	To       Peer   `json:"to"`
	Owner    string `json:"owner"`
	TeamID   string `json:"teamId"`
	TeamName string `json:"teamName"`
	Origin   Origin `json:"origin"`
	Text     string `json:"text"`
	// New starts another conversation. Otherwise the question continues the
	// open one between the same two agents and the same session of From.
	New bool `json:"new,omitempty"`
}

// AgentQuestion is the result of asking an agent.
type AgentQuestion struct {
	Question Question `json:"question"`
	// SeparateSession: To asked from its open terminal or a task, so another
	// session answers, which doesn't know that work.
	SeparateSession bool `json:"separateSession,omitempty"`
	// Paused: the question waits until the owner continues the two agents.
	Paused bool `json:"paused,omitempty"`
}

// TeamAgents is a team as the chat service needs it.
type TeamAgents struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Owner  string `json:"owner"`
	Agents []Peer `json:"agents"`
}

// TeamContext is the owner's current description of the agent that runs and
// the agents it may ask. AgentHive adds it to a run after checking membership.
type TeamContext struct {
	TeamName       string            `json:"teamName"`
	OwnRole        string            `json:"ownRole"`
	OwnDescription string            `json:"ownDescription,omitempty"`
	Peers          []TeamContextPeer `json:"peers,omitempty"`
}

type TeamContextPeer struct {
	Role        string `json:"role"`
	Name        string `json:"name"`
	Type        string `json:"type"`
	Status      string `json:"status"`
	Description string `json:"description,omitempty"`
}

// ErrNotBetweenAgents: the operation is only for conversations of two agents.
var ErrNotBetweenAgents = errors.New("this isn't a conversation between two agents")

// ErrConversationClosed: nobody can go on with this conversation.
var ErrConversationClosed = errors.New("the conversation is closed")

// TeamService is implemented like ConversationService, by the store and by the
// client. An agent that asked always gets an answer: the reply, or a sentence
// that says why there is none (Answer.Failed).
type TeamService interface {
	// AskAgent stores a question to another agent. An exact repeat of one that
	// is still open, from the same origin, returns the existing question.
	AskAgent(ctx context.Context, q NewAgentQuestion) (AgentQuestion, error)
	// PauseConversation holds new messages between the two agents, in all
	// their conversations.
	PauseConversation(ctx context.Context, id int64) (Conversation, error)
	// ContinueConversation lets the two agents go on and counts from 0 again.
	ContinueConversation(ctx context.Context, id int64) (Conversation, error)
	// StopConversation closes this conversation. Agents that wait for a reply
	// are told that the owner stopped it. AgentHive cancels the returned runs.
	StopConversation(ctx context.Context, id int64) ([]ActiveRun, error)
	// PutTeams replaces the list of teams. A conversation is closed when its
	// agents aren't both in its team anymore. asOf is when AgentHive started
	// to read the list: conversations that changed after it are left alone.
	PutTeams(ctx context.Context, teams []TeamAgents, asOf time.Time) error
}
