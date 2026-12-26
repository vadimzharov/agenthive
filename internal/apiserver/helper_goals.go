package apiserver

import (
	"io"
	"os"
	"strings"
)

const helperCapabilityIndexPath = "use/capabilities/index.md"

func (s *Server) helperCapabilityGoals() string {
	root, err := os.OpenRoot(s.docsDir)
	if err != nil {
		return ""
	}
	defer root.Close()
	file, err := root.Open(helperCapabilityIndexPath)
	if err != nil {
		return ""
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, 128*1024))
	if err != nil {
		return ""
	}
	return helperCapabilityGoalsSection(string(data))
}

func helperCapabilityGoalsSection(markdown string) string {
	lines := strings.Split(markdown, "\n")
	start := -1
	for i, line := range lines {
		if strings.HasPrefix(line, "## I want an agent that") {
			start = i
			break
		}
	}
	if start < 0 {
		return ""
	}
	end := len(lines)
	for i := start + 1; i < len(lines); i++ {
		if strings.HasPrefix(lines[i], "## ") {
			end = i
			break
		}
	}
	return strings.TrimSpace(strings.Join(lines[start:end], "\n"))
}
