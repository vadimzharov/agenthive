package instances

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/vadimzharov/agenthive/internal/chatapi"
)

func TestChatWakeMessageUsesSafePrefixAndQuestionPreview(t *testing.T) {
	q := chatapi.Question{ID: 42, Text: strings.Repeat("界", 205), Answer: &chatapi.Answer{Text: "-answer"}}
	got := ChatWakeMessage(q)
	if strings.HasPrefix(got, "-") || !strings.HasPrefix(got, "Answer from your owner to question 42: -answer\nQuestion: ") {
		t.Fatalf("unexpected wake message prefix: %q", got[:min(len(got), 100)])
	}
	if preview := strings.Split(strings.Split(got, "\nQuestion: ")[1], "\nGo on")[0]; utf8.RuneCountInString(preview) != 200 {
		t.Fatalf("question preview has %d characters, want 200", utf8.RuneCountInString(preview))
	}
	if !strings.HasSuffix(got, "Go on with the work that was waiting for it. If you already have this answer, ignore this message.") {
		t.Fatal("wake message is missing its continuation instruction")
	}
}

func TestChatWakeMessageNamesTeammateAndFailure(t *testing.T) {
	peer := &chatapi.Peer{Role: "architect", AgentName: "claude-1"}
	got := ChatWakeMessage(chatapi.Question{ID: 9, Text: "Review", To: peer, Answer: &chatapi.Answer{Text: "Looks good"}})
	if !strings.Contains(got, "Answer from your teammate architect (claude-1)") {
		t.Fatalf("teammate answer not identified: %q", got)
	}
	got = ChatWakeMessage(chatapi.Question{ID: 9, Text: "Review", To: peer, Answer: &chatapi.Answer{Text: "architect is stopped", Failed: true}})
	if !strings.Contains(got, "There is no answer from your teammate") || !strings.Contains(got, "architect is stopped") {
		t.Fatalf("failed teammate answer not identified: %q", got)
	}
}

func TestValidWakeSessionID(t *testing.T) {
	for _, id := range []string{"a", "abc-123_X", strings.Repeat("x", 128)} {
		if !ValidWakeSessionID(id) {
			t.Errorf("ValidWakeSessionID(%q) = false", id)
		}
	}
	for _, id := range []string{"", "../session", "a b", "x;echo-bad", strings.Repeat("x", 129)} {
		if ValidWakeSessionID(id) {
			t.Errorf("ValidWakeSessionID(%q) = true", id)
		}
	}
}
