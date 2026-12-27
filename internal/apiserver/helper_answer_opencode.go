package apiserver

import (
	"regexp"
	"strings"
)

// helperOpenCodeThink matches a <think> block on lines of its own. Some models
// write one at the start of every step, so an answer that needed a tool has
// several.
var helperOpenCodeThink = regexp.MustCompile(`(?ms)(?:^<think>[ \t]*$.*?^</think>[ \t]*$\n*)+`)

func helperOpenCodeAnswer(output string) string {
	// Persistent opencode tasks use the adapter's plain-text projection.
	return strings.TrimSpace(helperOpenCodeThink.ReplaceAllString(strings.ReplaceAll(output, "\r\n", "\n"), "\n"))
}
