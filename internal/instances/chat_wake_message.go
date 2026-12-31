package instances

import (
	"fmt"
	"regexp"

	"github.com/vadimzharov/agenthive/internal/chatapi"
)

var validWakeSessionID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

// ValidWakeSessionID reports whether a session identifier is safe to use in
// agent-specific commands and filesystem paths.
func ValidWakeSessionID(id string) bool { return validWakeSessionID.MatchString(id) }

// ChatWakeMessage formats the user answer for the session that asked it.
func ChatWakeMessage(q chatapi.Question) string {
	question := []rune(q.Text)
	if len(question) > 200 {
		question = question[:200]
	}
	answer := ""
	if q.Answer != nil {
		answer = q.Answer.Text
	}
	if q.To != nil {
		if q.Answer != nil && q.Answer.Failed {
			return fmt.Sprintf("There is no answer from your teammate %s (%s) to question %d: %s\nQuestion: %s", q.To.Role, q.To.AgentName, q.ID, answer, string(question))
		}
		return fmt.Sprintf("Answer from your teammate %s (%s) to question %d: %s\nQuestion: %s\nGo on with the work that was waiting for it. If you already have this answer, ignore this message.", q.To.Role, q.To.AgentName, q.ID, answer, string(question))
	}
	return fmt.Sprintf("Answer from your owner to question %d: %s\nQuestion: %s\nGo on with the work that was waiting for it. If you already have this answer, ignore this message.", q.ID, answer, string(question))
}
