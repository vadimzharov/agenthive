package apiserver

import (
	"regexp"
	"strings"

	"github.com/vadimzharov/agenthive/internal/instances"
)

func helperAnswer(agent instances.AgentType, output string, terminal bool) string {
	var answer string
	switch agent {
	case instances.AgentCodex:
		answer = helperCodexAnswer(output)
	case instances.AgentClaude:
		answer = helperClaudeAnswer(output, terminal)
	case instances.AgentOpenCode:
		answer = helperOpenCodeAnswer(output)
	case instances.AgentType("pi"):
		answer = helperPiAnswer(output)
	default:
		answer = strings.TrimSpace(output)
	}
	return normalizeHelperDocsLinks(helperWithoutLeadingThink(answer))
}

// helperDocsMarkdownLink matches a site path that ends in .md, as a link target
// or bare in the text, but not inside inline code or another host's URL. Models
// also add a slash after .md.
var helperDocsMarkdownLink = regexp.MustCompile("(^|[^\\p{L}\\p{N}_./:`-])(/docs/(?:[\\p{L}\\p{N}_-]+/)*)([\\p{L}\\p{N}_-]+)\\.md\\b/?")

func normalizeHelperDocsLinks(answer string) string {
	lines := strings.Split(answer, "\n")
	fenceChar, fenceSize := byte(0), 0
	for i, line := range lines {
		trimmed := strings.TrimLeft(line, " \t")
		indent := len(line) - len(trimmed)
		if fenceChar != 0 {
			if indent <= 3 && strings.HasPrefix(trimmed, strings.Repeat(string(fenceChar), fenceSize)) && strings.Trim(trimmed, string(fenceChar)+" ") == "" {
				fenceChar, fenceSize = 0, 0
			}
			continue
		}
		if indent <= 3 && len(trimmed) >= 3 && (trimmed[0] == '`' || trimmed[0] == '~') {
			count := 0
			for count < len(trimmed) && trimmed[count] == trimmed[0] {
				count++
			}
			if count >= 3 {
				fenceChar, fenceSize = trimmed[0], count
				continue
			}
		}
		lines[i] = helperDocsMarkdownLink.ReplaceAllStringFunc(line, func(link string) string {
			parts := helperDocsMarkdownLink.FindStringSubmatch(link)
			if parts[3] == "index" {
				return parts[1] + parts[2]
			}
			return parts[1] + parts[2] + parts[3] + "/"
		})
	}
	return strings.Join(lines, "\n")
}

func helperWithoutLeadingThink(answer string) string {
	trimmed := strings.TrimLeft(answer, " \t\r\n")
	if !strings.HasPrefix(trimmed, "<think>") {
		return answer
	}
	end := strings.Index(trimmed, "</think>")
	if end < 0 {
		return ""
	}
	return strings.TrimLeft(trimmed[end+len("</think>"):], " \t\r\n")
}
