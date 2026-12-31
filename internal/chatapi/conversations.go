package chatapi

import (
	"context"
	"errors"
	"time"
)

// Conversations are messages the owner starts (#1365). Each message, and each
// answer to a question asked in a conversation, becomes one unattended run of
// the agent that continues the conversation's session. The run's handoff is
// the reply. See docs/design/messaging.md, "How a message is delivered".
//
// The chat service keeps conversations and decides which run is next.
// AgentHive starts the runs, notices their end and reports the result.

// Limits of conversations. The first three are defaults an admin can change.
const (
	DefaultMaxRunsPerUser  = 5
	DefaultMessagesPerHour = 60
	DefaultRunMinutes      = 60
	// MaxWaitingMessages is how many messages may wait for one agent.
	MaxWaitingMessages = 20
	// MaxReplyBytes is the longest reply: the largest handoff.
	MaxReplyBytes = 16 * 1024
	// MaxRunOutputBytes is how much of a run's output is kept, from the end.
	MaxRunOutputBytes = 64 * 1024
	// MaxRestartWait is how long a run waits for a restarting agent before
	// AgentHive rejects it.
	MaxRestartWait = 15 * time.Minute
	// RunLease is how long AgentHive has to report on a run it was handed.
	RunLease = time.Minute
)

// ThreadKind says what an entry of the Chat list is.
type ThreadKind string

const (
	ThreadConversation ThreadKind = "conversation"
	// ThreadQuestion is a question from an open terminal or a task. A
	// question asked in a conversation belongs to the conversation.
	ThreadQuestion ThreadKind = "question"
	ThreadNote     ThreadKind = "note"
)

// ThreadState is what the list shows for an entry.
type ThreadState string

const (
	// ThreadAsking: an open question waits for the owner.
	ThreadAsking ThreadState = "asking"
	// ThreadWorking: a run is active.
	ThreadWorking ThreadState = "working"
	// ThreadWaiting: a message or an answer waits for the agent.
	ThreadWaiting ThreadState = "waiting"
	// ThreadRejected: the newest message wasn't delivered.
	ThreadRejected ThreadState = "rejected"
	// ThreadFailed: the newest run failed, or an answer couldn't be delivered.
	ThreadFailed ThreadState = "failed"
	// ThreadDone: replied, answered or dismissed; nothing is going on. The
	// only state of a note.
	ThreadDone ThreadState = "done"
)

// Thread is one entry of the Chat list.
type Thread struct {
	Kind ThreadKind `json:"kind"`
	// ID is a conversation ID or a question ID, depending on Kind.
	ID        int64       `json:"id"`
	AgentID   string      `json:"agentId"`
	AgentName string      `json:"agentName"`
	Owner     string      `json:"owner"`
	Title     string      `json:"title"`
	State     ThreadState `json:"state"`
	// QuestionStatus is set for questions, to tell answered from dismissed.
	QuestionStatus Status `json:"questionStatus,omitempty"`
	// FromTask tells a question or note of a task from one of a terminal.
	FromTask bool `json:"fromTask,omitempty"`
	// Between is set for a conversation between two agents.
	Between   *Between  `json:"between,omitempty"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// ThreadFilter selects entries. Owner is required.
type ThreadFilter struct {
	Owner   string
	AgentID string
	TeamID  string
	// Before is the Next of the previous page.
	Before string
	// Limit is 50 when 0, and at most 200. It counts Recent only.
	Limit int
}

// ThreadPage is one page of the list.
type ThreadPage struct {
	// Waiting has every entry in ThreadAsking and ThreadPaused, the one that
	// waits longest first. Only the first page has it.
	Waiting []Thread `json:"waiting"`
	// Recent has all others, last changed first.
	Recent []Thread `json:"recent"`
	// Next is empty on the last page.
	Next string `json:"next,omitempty"`
}

// Conversation is one conversation between an owner and an agent, or between
// two agents of a team.
type Conversation struct {
	ID        int64  `json:"id"`
	AgentID   string `json:"agentId"`
	AgentName string `json:"agentName"`
	Owner     string `json:"owner"`
	// Title is the start of the first message, on one line.
	Title     string      `json:"title"`
	State     ThreadState `json:"state"`
	CreatedAt time.Time   `json:"createdAt"`
	UpdatedAt time.Time   `json:"updatedAt"`
	// Between is set for a conversation between two agents.
	Between *Between `json:"between,omitempty"`
}

// ItemKind says what an entry in a conversation is.
type ItemKind string

const (
	// ItemMessage: the owner wrote it, or one agent to the other.
	ItemMessage ItemKind = "message"
	// ItemReply: the handoff of a run that left no question open.
	ItemReply ItemKind = "reply"
	// ItemQuestion and ItemNote: `ah ask owner`, `ah tell owner` in a run.
	ItemQuestion ItemKind = "question"
	ItemNote     ItemKind = "note"
	// ItemFailure: a run ended without a reply. Detail says why.
	ItemFailure ItemKind = "failure"
)

// MessageState is where a message of the owner stands.
type MessageState string

const (
	MessageWaiting MessageState = "waiting"
	MessageRunning MessageState = "running"
	// MessageDone: the run ended, whatever its result.
	MessageDone MessageState = "done"
	// MessageRejected: no run started. Detail says why.
	MessageRejected MessageState = "rejected"
	// MessageCancelled: the owner took it back while it was waiting.
	MessageCancelled MessageState = "cancelled"
)

// Item is one entry in a conversation, in the order it was written.
type Item struct {
	ID             int64     `json:"id"`
	ConversationID int64     `json:"conversationId"`
	Kind           ItemKind  `json:"kind"`
	Text           string    `json:"text,omitempty"`
	At             time.Time `json:"at"`
	// By, Channel and State are set for messages.
	By      string       `json:"by,omitempty"`
	Channel string       `json:"channel,omitempty"`
	State   MessageState `json:"state,omitempty"`
	Detail  string       `json:"detail,omitempty"`
	// Ahead counts the runs of this agent before a waiting message.
	Ahead int `json:"ahead,omitempty"`
	// CanResend is true for a rejected message and for the newest failure.
	CanResend bool `json:"canResend,omitempty"`
	// AgentID is the agent that wrote this entry, or that failed. Empty for
	// what the owner wrote.
	AgentID string `json:"agentId,omitempty"`
	// Question is set for questions and notes, with the answer, and for a
	// message from one agent to the other.
	Question *Question `json:"question,omitempty"`
	// Run is the run a message started, or the one that wrote this entry.
	Run *RunInfo `json:"run,omitempty"`
}

// RunInfo is what the owner sees of a run.
type RunInfo struct {
	ID        string     `json:"id"`
	AgentID   string     `json:"agentId,omitempty"`
	StartedAt *time.Time `json:"startedAt,omitempty"`
	EndedAt   *time.Time `json:"endedAt,omitempty"`
}

// ConversationDetail is a conversation with one page of its entries.
type ConversationDetail struct {
	Conversation
	// Run is the run the agent has now, for its live output and to stop it.
	// While a message is what it's about, that item has the same run.
	Run *RunInfo `json:"run,omitempty"`
	// Items are the newest entries that match, oldest first.
	Items []Item `json:"items"`
	More  bool   `json:"more"`
}

// NewMessage is a message of the owner. AgentHive has checked that By may
// write to this agent. ConversationID 0 starts a conversation.
type NewMessage struct {
	ConversationID int64  `json:"conversationId,omitempty"`
	AgentID        string `json:"agentId"`
	AgentName      string `json:"agentName"`
	Owner          string `json:"owner"`
	By             string `json:"by"`
	Channel        string `json:"channel"`
	Text           string `json:"text"`
}

// Run is one run AgentHive has to start.
type Run struct {
	// ID is a valid task ID, chosen by the chat service. Handing out the same
	// run again, or starting it twice, has no effect.
	ID             string `json:"id"`
	ConversationID int64  `json:"conversationId"`
	AgentID        string `json:"agentId"`
	AgentName      string `json:"agentName"`
	Owner          string `json:"owner"`
	// SessionID is the session to continue. Empty starts a new one.
	SessionID string `json:"sessionId,omitempty"`
	// Exactly one of Message and Question is set: what the run is about.
	Message *Item `json:"message,omitempty"`
	// Between is set when the run belongs to a conversation of two agents.
	// The run's agent is From or To. AgentHive checks the team again.
	Between *Between `json:"between,omitempty"`
	// Team is what the owner has told the agent about its team.
	Team *TeamContext `json:"team,omitempty"`
	// SeparateSession: the agent asked from its open terminal or a task, and
	// this session doesn't know that work.
	SeparateSession bool `json:"separateSession,omitempty"`
	// Question is an answered question of this conversation.
	Question       *Question `json:"question,omitempty"`
	TimeoutSeconds int       `json:"timeoutSeconds"`
	// FirstTriedAt is when AgentHive was first handed this run.
	FirstTriedAt time.Time `json:"firstTriedAt"`
}

// RunState is what AgentHive reports about a run it was handed.
type RunState string

const (
	// RunAccepted: the run is in the agent's queue. AgentHive will report its
	// end, also after a restart. Ends the lease.
	RunAccepted RunState = "accepted"
	// RunStarted: the agent works on it.
	RunStarted RunState = "started"
	// RunRetry: hand it out again after RetryAfterSeconds.
	RunRetry RunState = "retry"
	// RunRejected: it will never start. The message is rejected.
	RunRejected RunState = "rejected"
)

// RunUpdate is a report before the end of a run.
type RunUpdate struct {
	State             RunState `json:"state"`
	Detail            string   `json:"detail,omitempty"`
	RetryAfterSeconds int      `json:"retryAfterSeconds,omitempty"`
}

// RunOutcome is how a run ended.
type RunOutcome string

const (
	RunSucceeded RunOutcome = "succeeded"
	RunFailed    RunOutcome = "failed"
	RunCancelled RunOutcome = "cancelled"
)

// RunResult is the end of a run. Reporting it twice has no effect.
type RunResult struct {
	Outcome RunOutcome `json:"outcome"`
	// Reason is a sentence for the owner. Empty when it succeeded.
	Reason string `json:"reason,omitempty"`
	// SessionID is the session the next run of the conversation continues.
	// Empty keeps the one the conversation has.
	SessionID string `json:"sessionId,omitempty"`
	// Handoff is empty when the run wrote none, or an invalid one.
	Handoff   string     `json:"handoff,omitempty"`
	Output    string     `json:"output,omitempty"`
	StartedAt *time.Time `json:"startedAt,omitempty"`
	EndedAt   time.Time  `json:"endedAt"`
}

// ActiveRun is a run the chat service believes is accepted or started.
type ActiveRun struct {
	ID         string    `json:"id"`
	AgentID    string    `json:"agentId"`
	AcceptedAt time.Time `json:"acceptedAt"`
}

// DirectoryAgent is an agent its owner can write to from a chat app: it's
// persistent and has the Chat capability.
type DirectoryAgent struct {
	ID    string         `json:"id"`
	Name  string         `json:"name"`
	Owner string         `json:"owner"`
	State DirectoryState `json:"state"`
}

// DirectoryState is an agent's state as far as chat cares.
type DirectoryState string

const (
	DirectoryRunning DirectoryState = "running"
	DirectoryBusy    DirectoryState = "busy"
	// DirectoryStarting: starting or restarting. Messages wait.
	DirectoryStarting DirectoryState = "starting"
	// DirectoryStopped: messages are rejected.
	DirectoryStopped DirectoryState = "stopped"
)

// ConversationSettings are the limits an admin can change.
type ConversationSettings struct {
	// MaxRunsPerUser is at least 1.
	MaxRunsPerUser int `json:"maxRunsPerUser"`
	// MaxRuns is for the whole install. 0 means no limit.
	MaxRuns int `json:"maxRuns"`
	// MessagesPerHour is per agent, at least 1.
	MessagesPerHour int `json:"messagesPerHour"`
	// RunMinutes is the longest run, 1 to 1440.
	RunMinutes int `json:"runMinutes"`
	// MessagesBetweenAgents is per pair of agents, 2 to 1000. 0 in a request
	// keeps the value: an older AgentHive doesn't send it.
	MessagesBetweenAgents int `json:"messagesBetweenAgents"`
}

// Errors of conversations, next to those of questions.
var (
	ErrConversationNotFound = errors.New("conversation not found")
	ErrMessageNotFound      = errors.New("message not found")
	ErrRunNotFound          = errors.New("run not found")
	ErrTooManyWaiting       = errors.New("too many waiting messages")
	ErrTooManyMessages      = errors.New("too many messages in the last hour")
	// ErrRunActive: the conversation has a run, so it can't be deleted.
	ErrRunActive = errors.New("the agent is working on this conversation")
	// ErrNotWaiting: the message can't be taken back or sent again now.
	ErrNotWaiting = errors.New("the message can't be changed anymore")
)

// ConversationService is implemented by the store in the chat service, and by
// the client AgentHive uses.
type ConversationService interface {
	// Threads returns the Chat list: conversations, questions from terminals
	// and tasks, and notes.
	Threads(ctx context.Context, f ThreadFilter) (ThreadPage, error)
	// SendMessage stores a message, and starts a conversation if there is
	// none. ErrConversationNotFound also covers a conversation with another
	// agent or owner.
	SendMessage(ctx context.Context, m NewMessage) (Item, error)
	// GetConversation returns a conversation and its newest entries. before
	// is an item ID for older ones, limit is 100 when 0 and at most 200.
	GetConversation(ctx context.Context, id, before int64, limit int) (ConversationDetail, error)
	// GetItem returns one entry with its conversation, for permission checks.
	GetItem(ctx context.Context, id int64) (Item, Conversation, error)
	// CancelMessage takes back a message that waits and wasn't handed out.
	CancelMessage(ctx context.Context, id int64) (Item, error)
	// Resend starts another run for a rejected message, or for what the
	// failed run was about.
	Resend(ctx context.Context, id int64) (Item, error)
	// DeleteConversation deletes it with its questions, notes and output.
	DeleteConversation(ctx context.Context, id int64) error
	// GetRun returns a run with its conversation, and its output once it ended.
	GetRun(ctx context.Context, id string) (RunInfo, Conversation, string, error)

	// Runs waits for runs AgentHive has to start: at most one per agent that
	// isn't finished, in the order they were written, within the limits. Each
	// is leased for RunLease.
	Runs(ctx context.Context, wait time.Duration) ([]Run, error)
	// UpdateRun reports on a run that was handed out.
	UpdateRun(ctx context.Context, id string, u RunUpdate) error
	// FinishRun stores the result. If the run left a question open or an
	// answer undelivered, its handoff isn't the reply yet.
	FinishRun(ctx context.Context, id string, r RunResult) error
	// ActiveRuns lists what AgentHive has to account for after a restart.
	ActiveRuns(ctx context.Context) ([]ActiveRun, error)

	// PutDirectory replaces the list of agents owners can write to.
	PutDirectory(ctx context.Context, agents []DirectoryAgent) error
	GetConversationSettings(ctx context.Context) (ConversationSettings, error)
	PutConversationSettings(ctx context.Context, s ConversationSettings) error
}
