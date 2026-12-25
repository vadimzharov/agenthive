package apiserver

import (
	"strings"

	"github.com/vadimzharov/agenthive/internal/instances"
)

func helperAnswer(agent instances.AgentType, output string) string {
	switch agent {
	case instances.AgentCodex:
		return helperCodexAnswer(output)
	case instances.AgentClaude:
		return helperClaudeAnswer(output)
	case instances.AgentOpenCode:
		return helperOpenCodeAnswer(output)
	case instances.AgentType("pi"):
		return helperPiAnswer(output)
	default:
		return strings.TrimSpace(output)
	}
}
