// Package chatchannel defines the transport boundary for chat channels.
// Dispatch, ownership checks, retries, and question matching belong to the
// chat service; implementations only exchange channel messages and events.
package chatchannel

import (
	"context"
	"time"
)

// Question is the owner-facing information a channel needs to present a
// question. The owner is an internal identity and must not be exposed by a
// channel unless it is explicitly used for a confirmation message.
type Question struct {
	ID        int64
	AgentName string
	Text      string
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

// LinkCode is a short-lived code sent by a user to link their account.
type LinkCode struct {
	ExternalUserID string
	Code           string
}

// Callbacks deliver user actions to the common chat service. Implementations
// must call these only for private chats from human accounts.
type Callbacks interface {
	Answer(context.Context, Answer) error
	Link(context.Context, LinkCode) error
}

// Account identifies one account on a channel. It is opaque to the common
// dispatcher apart from being a stable recipient identifier.
type Account struct {
	ExternalUserID string
	DisplayName    string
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
	SendQuestion(context.Context, Account, Question) error
	SendNote(context.Context, Account, Note) error
	UpdateQuestion(context.Context, Account, int64, QuestionState) error
}

// Linker adds account-linking operations to a channel implementation.
type Linker interface {
	Channel
	BotUsername(context.Context) (string, error)
	SendLinkConfirmation(context.Context, Account, string) error
	SendLinkCode(context.Context, Account, string, time.Time) error
	Unlink(context.Context, Account) error
}
