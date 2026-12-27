package apiserver

import "strings"

// helperClaudeAnswer removes Claude Code's own diagnostic lines from the
// start of the output. When terminal is true the question has finished;
// when false it is still running. The behaviour differs only in how an
// "only warnings" output is handled: running returns "" (so the panel
// keeps showing "Working"), finished returns the full output (the
// existing fallback rule).
func helperClaudeAnswer(output string, terminal bool) string {
	// The built-in Claude adapter projects the final text stream to plain
	// lines, so the complete log (including a timed-out partial answer) is it.
	// Claude Code may prepend its own diagnostic lines (e.g.
	// "[claude-code:unrecognized_model] ...") before the actual answer.
	// Strip those lines from the start only; text later in the answer stays.

	// Split on \n without converting \r\n → \n so answer line endings
	// are preserved. We handle \r only when examining leading lines.
	lines := strings.Split(output, "\n")
	start := 0
	for start < len(lines) {
		line := strings.TrimRight(lines[start], "\r")
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "[claude-code:") {
			start++
			continue
		}
		break
	}

	if start == len(lines) {
		// Every line was a warning or empty.
		if terminal {
			// Finished with only warnings — fall back to the full output
			// (same rule as other helpers when no answer is found).
			return strings.TrimSpace(output)
		}
		// Still running and only warnings so far — return empty so the
		// panel keeps showing "Working".
		return ""
	}

	// Check for an incomplete last line that could still become a
	// [claude-code:… line. Only apply while the question is running
	// and nothing but warnings came before that line (start is at the
	// last line or past it). Once the question has finished or an
	// answer has already started, the output is final.
	if !terminal && !strings.HasSuffix(output, "\n") && start >= len(lines)-1 {
		last := lines[len(lines)-1]
		lastClean := strings.TrimRight(last, "\r")
		trimmed := strings.TrimSpace(lastClean)

		// The incomplete last line could become a [claude-code:… line.
		// Check all prefixes that could lead to it:
		// "[", "[c", "[cl", "[cla", "[clau", "[claude", "[claude-",
		// "[claude-c", "[claude-co", "[claude-co]", etc.
		if startsWithPotentialWarningPrefix(trimmed) {
			// Only warnings so far — return empty so the panel keeps
			// showing "Working".
			return ""
		}
	}

	return strings.TrimSpace(strings.Join(lines[start:], "\n"))
}

// startsWithPotentialWarningPrefix returns true if s could become a
// [claude-code:… line once more characters are appended.
func startsWithPotentialWarningPrefix(s string) bool {
	const prefix = "[claude-code:"
	if strings.HasPrefix(s, prefix) {
		return true
	}
	if len(s) < len(prefix) && strings.HasPrefix(prefix, s) {
		return true
	}
	return false
}
