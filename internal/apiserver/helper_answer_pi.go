package apiserver

import "strings"

func helperPiAnswer(output string) string {
	lines := strings.Split(strings.ReplaceAll(output, "\r\n", "\n"), "\n")
	for i, line := range lines {
		if helperCodexTokenSummary(strings.ToLower(strings.TrimSpace(line))) {
			lines = lines[:i]
			break
		}
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}
