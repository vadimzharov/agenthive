package apiserver

import "strings"

func helperClaudeAnswer(output string) string {
	// The built-in Claude adapter projects the final text stream to plain
	// lines, so the complete log (including a timed-out partial answer) is it.
	return strings.TrimSpace(output)
}
