package apiserver

import "strings"

func helperPiAnswer(output string) string {
	output = strings.ReplaceAll(output, "\r\n", "\n")
	if strings.HasPrefix(strings.TrimSpace(output), "<think>") {
		if end := strings.Index(output, "</think>"); end >= 0 {
			output = output[end+len("</think>"):]
		}
	}
	return strings.TrimSpace(output)
}
