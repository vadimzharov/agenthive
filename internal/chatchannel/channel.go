// Package chatchannel defines the transport boundary for chat channels.
// Dispatch, ownership checks, retries, and question matching belong to the
// chat service; implementations only exchange channel messages and events.
package chatchannel

import (
	"context"
)

// Question is the owner-facing information a channel needs to present a
// question. The owner is an internal identity and must not be exposed by a
// channel unless it is explicitly used for a confirmation message.
type Question struct {
	ID            int64
	AgentName     string
	Text          string
	AnswerText    string
	AnsweredBy    string
	AnswerChannel string
}

// Note is a message addressed to an account, without an answer expected.
type Note struct {
	AgentName string
	Text      string
}

// Answer is a response received from a linked external account.
type Answer struct {
	ExternalUserID string
	QuestionID     int64
	Text           string
}

// Update is one verified private-chat action from a human account. Offset and
// bot identity let the service store handling and polling progress atomically.
type Update struct {
	ExternalUserID   string
	DisplayName      string
	Text             string
	ReplyToMessageID string
	CallbackData     string
	CallbackQueryID  string
	Unsupported      bool
	CodeAttempt      bool
	CodeHash         string
	Offset           int64
	BotID            string
	BotUsername      string
}

// Callbacks deliver channel events to the common chat service. Receive must
// commit the event and update offset together before returning nil.
type Callbacks interface {
	Receive(context.Context, Update) error
}

// Account identifies one account on a channel. It is opaque to the common
// dispatcher apart from being a stable recipient identifier.
type Account struct {
	ExternalUserID string
	DisplayName    string
}

// QuestionChoice is a channel button that selects one open question.
type QuestionChoice struct {
	ID    int64
	Label string
}

// QuestionState is the state a channel should show on an existing question.
type QuestionState string

const (
	QuestionAnswered  QuestionState = "answered"
	QuestionDismissed QuestionState = "dismissed"
)

// Channel is one message transport. Start owns any readers it needs until
// Stop is called or ctx is canceled. Implementations must not decide which
// owner or question a message belongs to.
type Channel interface {
	Start(context.Context, Callbacks) error
	Stop(context.Context) error
	SendQuestion(context.Context, Account, Question) (string, error)
	SendQuestionFile(context.Context, Account, Question) error
	SendNote(context.Context, Account, Note) error
	SendFile(context.Context, Account, string, string) error
	UpdateQuestion(context.Context, Account, Question, QuestionState) error
	SendNotice(context.Context, Account, string) error
	AcknowledgeCallback(context.Context, string, string) error
}

// QuestionChooser sends short-lived question selection buttons.
type QuestionChooser interface {
	SendQuestionChoices(context.Context, Account, string, []QuestionChoice) error
}

// Linker adds account-linking operations to a channel implementation.
type Linker interface {
	Channel
	BotUsername(context.Context) (string, error)
	SendLinkConfirmation(context.Context, Account, string) error
	Unlink(context.Context, Account) error
}
