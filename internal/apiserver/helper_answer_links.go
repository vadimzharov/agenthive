package apiserver

import (
	"regexp"
	"strings"
)

// helperDocsMarkdownLinkInAnswer matches Markdown-style links with a /docs/
// target: [label](/docs/...). The label group is captured so it can be kept
// when the page doesn't exist.
//
// Group 1: label text
// Group 2: the /docs/ path (without anchor/query)
var helperDocsMarkdownLinkInAnswer = regexp.MustCompile(`\[([^\]]*)\]\((\/docs\/[\p{L}\p{N}_-]+(?:/[\p{L}\p{N}_-]+)*(?:\.md)?/?)(?:#[^)]*)?(?:\?[^)]*)?\)`)

// helperDocsBarePath matches /docs/ paths in bare text (not inside a
// Markdown link). The path may end in .md, /, or be followed by #anchor
// or ?query. The trailing characters are consumed so they aren't matched
// again.
//
// Group 1: the /docs/ path (without anchor/query)
// Group 2: optional trailing anchor/query/punctuation (consumed, not used)
var helperDocsBarePath = regexp.MustCompile(`(\/docs\/[\p{L}\p{N}_-]+(?:/[\p{L}\p{N}_-]+)*(?:\.md)?/?)((?:#[\w_-]+)?(?:\?[^ \t` + "`" + `>)]*)?[ \t` + "`" + `>)]?)`)

func (s *Server) validateHelperAnswerLinks(answer string) string {
	if s.docsDir == "" {
		return answer
	}
	pages := s.loadHelperPagesForLinks()
	if pages == nil {
		return answer
	}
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
		// First replace Markdown links
		line = helperDocsMarkdownLinkInAnswer.ReplaceAllStringFunc(line, func(match string) string {
			parts := helperDocsMarkdownLinkInAnswer.FindStringSubmatch(match)
			label := parts[1]
			pagePath := parts[2]
			if s.helperPageExists(pages, pagePath) {
				return match
			}
			// Keep the label, drop the link
			return label
		})
		// Then replace bare paths (after Markdown links are handled, so we
		// don't double-process them)
		line = helperDocsBarePath.ReplaceAllStringFunc(line, func(match string) string {
			parts := helperDocsBarePath.FindStringSubmatch(match)
			pagePath := parts[1]
			trailing := parts[2]
			if s.helperPageExists(pages, pagePath) {
				return match
			}
			// Drop the path but keep any trailing punctuation
			return trailing
		})
		lines[i] = line
	}
	return strings.Join(lines, "\n")
}

func (s *Server) loadHelperPagesForLinks() map[string]struct{} {
	s.helperDocsPagesOnce.Do(func() {
		s.helperDocsPages = s.loadHelperOtherDocs()
	})
	pages := make(map[string]struct{}, len(s.helperDocsPages)*3)
	for _, p := range s.helperDocsPages {
		rel := strings.TrimSuffix(p.Path, ".md")
		// Store with /docs/ prefix in the canonical form
		canonical := "/docs/" + rel
		pages[canonical] = struct{}{}
		// Also store the directory form (for index pages)
		if strings.HasSuffix(rel, "/index") {
			dirForm := strings.TrimSuffix(rel, "/index")
			pages["/docs/"+dirForm] = struct{}{}
			pages["/docs/"+dirForm+"/"] = struct{}{}
		}
		// Also store with trailing slash
		pages[canonical+"/"] = struct{}{}
	}
	return pages
}

func (s *Server) helperPageExists(pages map[string]struct{}, rawPath string) bool {
	// Strip anchor and query first
	p := strings.SplitN(rawPath, "#", 2)[0]
	p = strings.SplitN(p, "?", 2)[0]
	// Strip trailing .md and /
	p = strings.TrimSuffix(p, ".md")
	p = strings.TrimSuffix(p, "/")
	if p == "/docs" {
		p = "/docs/"
	}
	_, ok := pages[p]
	return ok
}
