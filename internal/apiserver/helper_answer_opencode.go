package apiserver

import "strings"

func helperOpenCodeAnswer(output string) string {
	// Persistent opencode tasks use the adapter's plain-text projection.
	return strings.TrimSpace(output)
}
