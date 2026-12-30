package instances

import (
	"strings"

	"github.com/vadimzharov/agenthive/internal/chatapi"
)

const (
	chatOwnerMessageStart = "--- BEGIN OWNER MESSAGE ---"
	chatOwnerMessageEnd   = "--- END OWNER MESSAGE ---"
)

// chatRunRules holds for every chat run. The task handoff contract follows
// the text of the run, see taskHandoffInstruction.
const chatRunRules = `How this conversation works:
- The task handoff is your reply. Your owner reads only the handoff, not your output, so put the complete answer in it, also when the answer is short.
- Nobody is at the terminal. This conversation has its own session, separate from the agent's open terminal, so you don't know what was said there.
- If you need a decision, run: ah ask owner "<question>". If no answer comes, end the run. The answer starts the next run of this conversation, and the handoff of that run is then your reply.`

// ChatRunInstructions returns what a chat run is told. The owner's text is
// kept between markers that it can't close itself.
func ChatRunInstructions(run chatapi.Run) string {
	if run.Question != nil {
		return ChatWakeMessage(*run.Question) + "\n\n" + chatRunRules
	}
	text := ""
	if run.Message != nil {
		text = run.Message.Text
	}
	for _, marker := range []string{chatOwnerMessageStart, chatOwnerMessageEnd} {
		text = strings.ReplaceAll(text, marker, "[marker removed]")
	}
	return "Your owner sent you the message between the markers through AgentHive Chat. Do what it asks.\n\n" +
		chatOwnerMessageStart + "\n" + text + "\n" + chatOwnerMessageEnd + "\n\n" + chatRunRules
}
