package apiserver

import (
	"strings"

	"github.com/vadimzharov/agenthive/internal/instances"
)

func helperAnswer(agent instances.AgentType, output string, terminal bool) string {
	var answer string
	switch agent {
	case instances.AgentCodex:
		answer = helperCodexAnswer(output)
	case instances.AgentClaude:
		answer = helperClaudeAnswer(output, terminal)
	case instances.AgentOpenCode:
		answer = helperOpenCodeAnswer(output)
	case instances.AgentType("pi"):
		answer = helperPiAnswer(output)
	default:
		answer = strings.TrimSpace(output)
	}
	return helperWithoutLeadingThink(answer)
}

func helperWithoutLeadingThink(answer string) string {
	trimmed := strings.TrimLeft(answer, " \t\r\n")
	if !strings.HasPrefix(trimmed, "<think>") {
		return answer
	}
	end := strings.Index(trimmed, "</think>")
	if end < 0 {
		return ""
	}
	return strings.TrimLeft(trimmed[end+len("</think>"):], " \t\r\n")
}
