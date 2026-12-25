package apiserver

import "strings"

func helperCodexAnswer(output string) string {
	lines := strings.Split(strings.ReplaceAll(output, "\r\n", "\n"), "\n")
	start, end := -1, len(lines)
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if start < 0 && (trimmed == "codex" || strings.HasPrefix(trimmed, "codex ")) {
			start = i + 1
			continue
		}
		if start >= 0 && strings.HasPrefix(strings.ToLower(trimmed), "tokens used") {
			end = i
			break
		}
	}
	if start < 0 {
		return strings.TrimSpace(output)
	}
	return strings.TrimSpace(strings.Join(lines[start:end], "\n"))
}
