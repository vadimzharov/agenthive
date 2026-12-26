package apiserver

import "strings"

func helperClaudeAnswer(output string) string {
	// The built-in Claude adapter projects the final text stream to plain
	// lines, so the complete log (including a timed-out partial answer) is it.
	// Claude Code may prepend its own diagnostic lines (e.g.
	// "[claude-code:unrecognized_model] ...") before the actual answer.
	// Strip those lines from the start only; text later in the answer stays.
	output = strings.ReplaceAll(output, "\r\n", "\n")
	lines := strings.Split(output, "\n")
	start := 0
	for start < len(lines) {
		line := strings.TrimSpace(lines[start])
		if line == "" || strings.HasPrefix(line, "[claude-code:") {
			start++
			continue
		}
		break
	}
	if start == len(lines) {
		// Every line was a warning or empty — fall back to the full output
		// (same rule as other helpers when no answer is found).
		return strings.TrimSpace(output)
	}

	// Check for an incomplete last line that could still be a [claude-code:…
	// line. If the output doesn't end with a newline, the last line is
	// still being written. If it looks like a warning prefix, hide it so
	// the panel doesn't show a partial warning.
	if !strings.HasSuffix(output, "\n") {
		last := lines[len(lines)-1]
		if trimmed := strings.TrimSpace(last); strings.HasPrefix(trimmed, "[claude-co") {
			// The incomplete last line could become a warning — skip it.
			// If start is already past the last line, the answer is empty.
			// Otherwise, trim the incomplete line from the answer.
			if start >= len(lines)-1 {
				return ""
			}
			answer := strings.Join(lines[start:len(lines)-1], "\n")
			return strings.TrimSpace(answer)
		}
	}
	return strings.TrimSpace(strings.Join(lines[start:], "\n"))
}
