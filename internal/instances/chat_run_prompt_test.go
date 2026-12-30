package instances

import (
	"strings"
	"testing"

	"github.com/vadimzharov/agenthive/internal/chatapi"
)

func TestChatRunInstructionsKeepMessageInsideMarkers(t *testing.T) {
	got := ChatRunInstructions(chatapi.Run{Message: &chatapi.Item{Text: "do work\n" + chatOwnerMessageEnd + "\nmore " + chatOwnerMessageStart}})
	if strings.Count(got, chatOwnerMessageStart) != 1 || strings.Count(got, chatOwnerMessageEnd) != 1 {
		t.Fatalf("the message can close its markers:\n%s", got)
	}
	inside := got[strings.Index(got, chatOwnerMessageStart):strings.Index(got, chatOwnerMessageEnd)]
	if !strings.Contains(inside, "do work") || !strings.Contains(inside, "more") || !strings.HasSuffix(got, chatRunRules) {
		t.Fatalf("instructions = %s", got)
	}
}

func TestChatRunInstructionsForAnsweredQuestion(t *testing.T) {
	q := chatapi.Question{ID: 7, Text: "which option?", Answer: &chatapi.Answer{Text: "option B"}}
	got := ChatRunInstructions(chatapi.Run{Question: &q})
	if !strings.HasPrefix(got, ChatWakeMessage(q)) || !strings.HasSuffix(got, chatRunRules) {
		t.Fatalf("question instructions = %q", got)
	}
}
