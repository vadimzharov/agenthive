package apiserver

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// helperDocsMarkdownLinkInAnswer matches Markdown-style links with a /docs/
// target: [label](/docs/...). The label group is captured so it can be kept
// when the page doesn't exist.
//
// Group 1: label text
// Group 2: the /docs/ path (without anchor/query)
var helperDocsMarkdownLinkInAnswer = regexp.MustCompile(`\[([^\]]*)\]\((\/docs\/[\p{L}\p{N}_-]+(?:/[\p{L}\p{N}_-]+)*(?:\.md)?/?)(?:#[^)]*)?(?:\?[^)]*)?\)`)

// helperDocsBarePath matches /docs/ paths in bare text (not inside a
// Markdown link), with an optional .md, trailing slash, #anchor and ?query.
//
// Group 1: the /docs/ path (without anchor/query)
var helperDocsBarePath = regexp.MustCompile(`(/docs/[\p{L}\p{N}_-]+(?:/[\p{L}\p{N}_-]+)*(?:\.md)?/?)(?:#[\w-]+)?(?:\?[^\s` + "`" + `>)]*)?`)

// helperDocsPathStandsAlone reports whether line[start:end] is a path of its
// own: not the end of a longer address or path (https://example.com/docs/x,
// web/docs/x), and not a file of another type (/docs/images/x.png).
func helperDocsPathStandsAlone(line string, start, end int) bool {
	if before, _ := utf8.DecodeLastRuneInString(line[:start]); start > 0 &&
		(unicode.IsLetter(before) || unicode.IsDigit(before) || strings.ContainsRune("/.:_-~%@]", before)) {
		return false
	}
	if rest := line[end:]; strings.HasPrefix(rest, ".") {
		next, _ := utf8.DecodeRuneInString(rest[1:])
		return !unicode.IsLetter(next) && !unicode.IsDigit(next)
	}
	return true
}

// helperDocsRewriteIndexPath rewrites /docs/.../index and /docs/.../index/
// to /docs/.../ so the link points to the folder the docs site actually serves.
// It returns the rewritten path and true when a rewrite applies; otherwise
// it returns the input unchanged and false.
// It does NOT rewrite /docs/.../index.md (that works at /docs/.../index).
func helperDocsRewriteIndexPath(path string) (string, bool) {
	// Must not end with .md (that's a real file path, not an index rewrite)
	if strings.HasSuffix(path, ".md") {
		return path, false
	}
	// Strip trailing slash for the check
	stripped := strings.TrimSuffix(path, "/")
	if !strings.HasSuffix(stripped, "/index") {
		return path, false
	}
	// The last segment is exactly "index" — rewrite to the parent folder.
	folder := stripped[:len(stripped)-len("/index")]
	return folder + "/", true
}

func (s *Server) validateHelperAnswerLinks(answer string) string {
	if s.docsDir == "" {
		return answer
	}
	pages := s.loadDocsPagesForLinks()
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
			// Try rewriting /docs/.../index or /docs/.../index/ to /docs/.../
			// before checking pageExists, so the link points to the folder the
			// docs site actually serves (index.md is served at the folder path,
			// not at /index/).
			if folder, ok := helperDocsRewriteIndexPath(pagePath); ok && s.pageExists(pages, folder) {
				innerStart := strings.Index(match, "(") + 1
				innerEnd := len(match) - 1 // strip closing )
				suffix := match[innerStart+len(pagePath) : innerEnd]
				return "[" + label + "](" + folder + suffix + ")"
			}
			if s.pageExists(pages, pagePath) {
				return match
			}
			// Keep the label, drop the link
			return label
		})
		// Then replace bare paths (after Markdown links are handled, so we
		// don't double-process them). Don't leave a hole in the text: a missing page without a label
		// becomes "the documentation".
		var out strings.Builder
		done := 0
		for _, m := range helperDocsBarePath.FindAllStringSubmatchIndex(line, -1) {
			barePath := line[m[2]:m[3]]
			if !helperDocsPathStandsAlone(line, m[0], m[1]) {
				continue
			}
			// Try rewriting /docs/.../index or /docs/.../index/ to /docs/.../
			// before checking pageExists, so the bare path points to the folder
			// the docs site actually serves.
			if folder, ok := helperDocsRewriteIndexPath(barePath); ok && s.pageExists(pages, folder) {
				suffix := line[m[3]:m[1]]
				out.WriteString(line[done:m[0]])
				out.WriteString(folder + suffix)
				done = m[1]
				continue
			}
			if s.pageExists(pages, barePath) {
				continue
			}
			out.WriteString(line[done:m[0]])
			out.WriteString("the documentation")
			done = m[1]
		}
		out.WriteString(line[done:])
		line = out.String()
		lines[i] = line
	}
	return strings.Join(lines, "\n")
}

// loadDocsPagesForLinks builds a set of known /docs/ paths by scanning the
// docs folder directly with filepath.WalkDir, the same pages handleDocs
// serves. This avoids depending on llms.txt which may be incomplete.
// It returns nil when the docs folder cannot be opened (so answers pass
// through unchanged).
func (s *Server) loadDocsPagesForLinks() map[string]struct{} {
	s.docsPagesOnce.Do(func() {
		pages := make(map[string]struct{})
		_ = filepath.WalkDir(s.docsDir, func(filePath string, entry os.DirEntry, err error) error {
			if err != nil || entry.IsDir() {
				return nil
			}
			rel, err := filepath.Rel(s.docsDir, filePath)
			if err != nil {
				return nil
			}
			rel = filepath.ToSlash(rel)
			if !strings.HasSuffix(rel, ".md") && !strings.HasSuffix(rel, "index.html") {
				return nil
			}
			// Convert to /docs/ path form
			var docPath string
			if strings.HasSuffix(rel, "index.html") {
				docPath = "/docs/" + strings.TrimSuffix(rel, "index.html")
			} else {
				docPath = "/docs/" + strings.TrimSuffix(rel, ".md")
			}
			// Store canonical form (no trailing slash) and with trailing slash
			pages[docPath] = struct{}{}
			pages[docPath+"/"] = struct{}{}
			// For index pages, also store the directory form (both with and
			// without trailing slash)
			if strings.HasSuffix(rel, "index.md") {
				dirForm := "/docs/" + strings.TrimSuffix(rel, "index.md")
				// dirForm ends with / (e.g., /docs/use/agents/)
				pages[dirForm] = struct{}{}
				pages[dirForm+"/"] = struct{}{}
				// Also store without trailing slash (pageExists strips it)
				pages[strings.TrimSuffix(dirForm, "/")] = struct{}{}
			}
			return nil
		})
		if len(pages) > 0 {
			s.docsPages = pages
		}
	})
	return s.docsPages
}

func (s *Server) pageExists(pages map[string]struct{}, rawPath string) bool {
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
