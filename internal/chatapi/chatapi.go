// Package chatapi is the contract between AgentHive and the optional chat
// service: the types on the wire and the operations. AgentHive calls the chat
// service; the chat service never calls AgentHive and has no rights in
// Kubernetes. See docs/design/messaging.md, "The internal API".
//
// The chat service keeps questions and answers. It doesn't decide who may see
// them: AgentHive checks every caller and passes the owner and the agent.
package chatapi

import (
	"context"
	"errors"
	"io"
	"time"
)

// Limits checked by both sides.
const (
	// MaxTextBytes is the longest question, note or answer.
	MaxTextBytes = 16 * 1024
	// MaxOpenQuestions is how many unanswered questions one agent may have.
	MaxOpenQuestions = 20
	// MaxQuestionsPerHour counts an agent's questions and notes together.
	MaxQuestionsPerHour = 60
	// MaxWait is the longest single long-poll. Callers repeat it.
	MaxWait = 25 * time.Second
	// WaiterGrace is how long after its last poll a waiting `ah answer`
	// still counts as alive.
	WaiterGrace = 45 * time.Second
	// DefaultHistoryDays is how long answered questions and notes are kept.
	DefaultHistoryDays = 90
)

// Kind tells a question from a note, which expects no answer.
type Kind string

const (
	KindQuestion Kind = "question"
	KindNote     Kind = "note"
)

// Status is where a question stands for its owner.
type Status string

const (
	StatusOpen     Status = "open"
	StatusAnswered Status = "answered"
	// StatusClosed: dismissed by the owner, or the agent was deleted.
	StatusClosed Status = "closed"
	// StatusNote is the only status of a note.
	StatusNote Status = "note"
)

// Delivery is where the answer stands for the agent.
type Delivery string

const (
	// DeliveryNone: nothing to deliver (not answered, or a note).
	DeliveryNone Delivery = "none"
	// DeliveryPending: answered, and the agent doesn't have it yet.
	DeliveryPending Delivery = "pending"
	// DeliveryDelivered: the agent has the answer.
	DeliveryDelivered Delivery = "delivered"
	// DeliveryFailed: given up; Detail says why. The owner can try again.
	DeliveryFailed Delivery = "failed"
)

// Channel names of answers. A chat app's channel is its connection's name.
const (
	ChannelWeb      = "web"
	ChannelTelegram = "telegram"
)

// Origin says which session asked, so that the answer goes back to it.
type Origin struct {
	// SessionID is the agent CLI's own session ID. Empty when unknown.
	SessionID string `json:"sessionId,omitempty"`
	// TaskID is set when a task run asked instead of a terminal session.
	TaskID string `json:"taskId,omitempty"`
	// ConversationID is set by the chat service when TaskID is the run of a
	// conversation. Its answer starts the conversation's next run, unless the
	// run that asked is still waiting for it.
	ConversationID int64 `json:"conversationId,omitempty"`
}

// Question is one question or note, with its answer.
type Question struct {
	ID        int64  `json:"id"`
	Kind      Kind   `json:"kind"`
	AgentID   string `json:"agentId"`
	AgentName string `json:"agentName"`
	Owner     string `json:"owner"`
	Origin    Origin `json:"origin"`
	// To is the agent that is asked. Nil for a question to the owner.
	// BetweenID is the conversation of the two agents that has the question.
	To        *Peer     `json:"to,omitempty"`
	BetweenID int64     `json:"betweenId,omitempty"`
	Text      string    `json:"text"`
	CreatedAt time.Time `json:"createdAt"`
	Status    Status    `json:"status"`
	Answer    *Answer   `json:"answer,omitempty"`
	Delivery  Delivery  `json:"delivery"`
	// Detail explains DeliveryFailed, or why a pending delivery waits.
	Detail string `json:"detail,omitempty"`
	// Waiting is true while an `ah answer` is polling for this question.
	Waiting bool `json:"waiting"`
	// Parked is true once the agent was told to end its turn.
	Parked bool `json:"parked"`
}

// Answer is the first answer a question got.
type Answer struct {
	Text string `json:"text"`
	// By is the user who answered, as AgentHive names users.
	By      string    `json:"by"`
	Channel string    `json:"channel"`
	At      time.Time `json:"at"`
	// Failed: another agent was asked and there is no reply. Text says why.
	Failed bool `json:"failed,omitempty"`
}

// NewQuestion is what AgentHive sends for `ah ask owner` and `ah tell owner`.
// AgentID, AgentName and Owner come from the agent's key, never from the agent.
type NewQuestion struct {
	Kind      Kind   `json:"kind"`
	AgentID   string `json:"agentId"`
	AgentName string `json:"agentName"`
	Owner     string `json:"owner"`
	Origin    Origin `json:"origin"`
	Text      string `json:"text"`
}

// Take asks for an answer on behalf of the agent.
type Take struct {
	AgentID string `json:"agentId"`
	// WaitSeconds is how long this poll may block, at most MaxWait.
	WaitSeconds int `json:"waitSeconds"`
	// Park says that the agent stops waiting if there's no answer. Checking
	// for the answer and parking are one step, so no answer is lost between.
	Park bool `json:"park"`
}

// Filter selects questions. Empty fields don't filter.
type Filter struct {
	Owner   string
	AgentID string
	Status  Status
	// Before returns questions with a smaller ID, for paging.
	Before int64
	// Limit is 50 when 0, and at most 200.
	Limit int
}

// Page is a list of questions, newest first.
type Page struct {
	Questions []Question `json:"questions"`
	More      bool       `json:"more"`
}

// DeliveryResult reports what became of one delivery.
type DeliveryResult struct {
	// State is DeliveryDelivered, DeliveryFailed, or DeliveryPending to try
	// again after RetryAfterSeconds.
	State             Delivery `json:"state"`
	Detail            string   `json:"detail,omitempty"`
	RetryAfterSeconds int      `json:"retryAfterSeconds,omitempty"`
}

// ChannelLink is one owner account connection to a channel.
type ChannelLink struct {
	Channel        string    `json:"channel"`
	ExternalUserID string    `json:"externalUserId"`
	Owner          string    `json:"owner"`
	DisplayName    string    `json:"displayName"`
	LinkedAt       time.Time `json:"linkedAt"`
	Blocked        bool      `json:"blocked"`
}

// LinkCode contains only the digest persisted by the chat service.
type LinkCode struct {
	Channel string    `json:"channel"`
	Hash    string    `json:"hash"`
	Owner   string    `json:"owner"`
	Expires time.Time `json:"expiresAt"`
}

// ChannelService is the private API for linked external accounts.
type ChannelService interface {
	PutLinkCode(context.Context, LinkCode) error
	Links(context.Context, string) ([]ChannelLink, error)
	UnlinkOwner(context.Context, string, string) (ChannelLink, error)
	TelegramStatus(context.Context) (string, string, string, string, error)
}

// Settings are the chat settings an admin can change.
type Settings struct {
	HistoryDays int `json:"historyDays"`
}

// Agent is the identity tracked by the chat store for a known agent.
type Agent struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Owner string `json:"owner"`
}

// Errors the service returns; the client maps HTTP statuses back to them.
var (
	ErrNotFound = errors.New("question not found")
	// ErrAlreadyAnswered comes with the question, so callers can show the
	// answer that counted.
	ErrAlreadyAnswered = errors.New("the question was already answered")
	ErrClosed          = errors.New("the question is closed")
	ErrTooManyOpen     = errors.New("too many unanswered questions")
	ErrTooManyPerHour  = errors.New("too many questions in the last hour")
	ErrInvalid         = errors.New("invalid request")
	// ErrUnavailable: the service can't be reached.
	ErrUnavailable = errors.New("the chat service isn't available")
)

// Service is implemented by the store in the chat service, and by the client
// AgentHive uses. Tests on either side can use an in-memory store.
type Service interface {
	// Ask stores a question or a note. An exact repeat of a question that is
	// still open, from the same origin, returns the existing question.
	Ask(ctx context.Context, q NewQuestion) (Question, error)
	// Get returns one question.
	Get(ctx context.Context, id int64) (Question, error)
	// List returns the questions that match, newest first.
	List(ctx context.Context, f Filter) (Page, error)
	// CountOpen returns how many questions wait for an owner.
	CountOpen(ctx context.Context, owner string) (int, error)
	// Take waits for the answer and marks it delivered. ErrNotFound also
	// covers a question of another agent.
	Take(ctx context.Context, id int64, t Take) (Question, error)
	// AnswerQuestion stores the first answer. A later one gets
	// ErrAlreadyAnswered, together with the question.
	AnswerQuestion(ctx context.Context, id int64, a Answer) (Question, error)
	// Close dismisses an open question without an answer.
	Close(ctx context.Context, id int64) (Question, error)
	// Redeliver puts a failed delivery back to pending.
	Redeliver(ctx context.Context, id int64) (Question, error)
	// Deliveries waits for answers that AgentHive has to bring to the agent:
	// pending, due, and with no `ah answer` waiting for them. It leases them
	// for a minute, so a crash of AgentHive only delays them.
	Deliveries(ctx context.Context, wait time.Duration) ([]Question, error)
	// Delivered reports the result of one delivery.
	Delivered(ctx context.Context, id int64, r DeliveryResult) error
	// UpdateAgent follows a new name or owner. The history goes with the
	// agent to its new owner.
	UpdateAgent(ctx context.Context, agentID, name, owner string) error
	// DeleteAgent deletes an agent's questions and notes.
	DeleteAgent(ctx context.Context, agentID string) error
	GetSettings(ctx context.Context) (Settings, error)
	PutSettings(ctx context.Context, s Settings) error
	// Agents returns the identities known to the store.
	Agents(ctx context.Context) ([]Agent, error)
	// Export and Import use versioned JSON lines; imports preserve IDs and
	// require an empty destination store.
	Export(ctx context.Context, w io.Writer) error
	Import(ctx context.Context, r io.Reader) error
}
