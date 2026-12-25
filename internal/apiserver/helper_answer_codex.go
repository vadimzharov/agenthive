package apiserver

import (
	"strconv"
	"strings"
)

func helperCodexAnswer(output string) string {
	lines := strings.Split(strings.ReplaceAll(output, "\r\n", "\n"), "\n")
	start := -1
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "codex" || strings.HasPrefix(trimmed, "codex ") {
			start = i + 1
		}
	}
	if start < 0 {
		return strings.TrimSpace(output)
	}
	answer := lines[start:]
	for i, line := range answer {
		if !strings.EqualFold(strings.TrimSpace(line), "tokens used") || i+1 >= len(answer) {
			continue
		}
		if helperCodexTokenCount(answer[i+1]) && i+2 < len(answer) {
			return strings.TrimSpace(strings.Join(answer[i+2:], "\n"))
		}
	}
	for i, line := range answer {
		trimmed := strings.ToLower(strings.TrimSpace(line))
		if helperCodexTokenSummary(trimmed) {
			answer = answer[:i]
			break
		}
	}
	return strings.TrimSpace(strings.Join(answer, "\n"))
}

func helperCodexTokenSummary(line string) bool {
	fields := strings.Fields(line)
	if len(fields) != 3 || fields[0] != "tokens" || fields[1] != "used" {
		return false
	}
	return helperCodexTokenCount(fields[2])
}

func helperCodexTokenCount(value string) bool {
	_, err := strconv.ParseUint(strings.ReplaceAll(strings.TrimSpace(value), ",", ""), 10, 64)
	return err == nil
}
