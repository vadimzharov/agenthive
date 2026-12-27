package apiserver

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
)

type helperMarkdownSection struct {
	heading string
	anchor  string
	text    string
	level   int
}

var helperMarkdownHeading = regexp.MustCompile(`^(#{1,6})\s+(.+?)\s*#*\s*$`)
var helperMarkdownHeadingAttrs = regexp.MustCompile(`\s+\{([^}]*)\}\s*$`)
var helperMarkdownExplicitID = regexp.MustCompile(`(?:^|\s)#([\p{L}\p{N}_-]+)(?:\s|$)`)

func selectHelperMarkdown(markdown, anchor, pagePath string, hints []string) string {
	return selectHelperMarkdownLimit(markdown, anchor, pagePath, maxHelperDocsCharacters, hints)
}

func selectHelperMarkdownLimit(markdown, anchor, pagePath string, limit int, hints []string) string {
	return selectHelperMarkdownRanked(markdown, anchor, pagePath, limit, "", hints)
}

func selectHelperMarkdownRanked(markdown, anchor, pagePath string, limit int, question string, contextHints []string) string {
	sections := splitHelperMarkdownSections(markdown)
	if len(sections) == 0 {
		return truncateHelperRunes(markdown, limit)
	}
	selected := make([]bool, len(sections))
	order := make([]int, 0, len(sections))
	if anchor != "" {
		for i, section := range sections {
			if section.anchor == anchor || helperSlug(section.heading) == anchor {
				selected[i] = true
				order = append(order, i)
				for child := i + 1; child < len(sections) && sections[child].level > section.level; child++ {
					selected[child] = true
					order = append(order, child)
				}
				break
			}
		}
	}
	appendMatches := func(hints []string, headingOnly bool) {
		for i, section := range sections {
			if selected[i] {
				continue
			}
			headingMatch, textMatch := helperSectionMatch(section, hints)
			if headingMatch || !headingOnly && textMatch {
				selected[i] = true
				order = append(order, i)
			}
		}
	}
	appendMatches([]string{question}, true)
	appendMatches([]string{question}, false)
	appendMatches(contextHints, true)
	appendMatches(contextHints, false)
	if !anyHelperSelected(selected) {
		selected[0] = true
		order = append(order, 0)
	}

	// Build the full order: matching sections first (by relevance), then
	// remaining sections in page order. This way we fill available space
	// with non-matching content instead of omitting it.
	allOrder := make([]int, 0, len(sections))
	allOrder = append(allOrder, order...)
	for i := range sections {
		if !selected[i] {
			allOrder = append(allOrder, i)
		}
	}

	// Build omitted list (only sections that truly don't fit)
	var omitted []string
	for i, section := range sections {
		if !selected[i] {
			omitted = append(omitted, section.heading)
		}
	}
	for range len(sections) + 1 {
		notice := ""
		if len(omitted) > 0 {
			notice = truncateHelperRunes("[Documentation omitted: headings "+strings.Join(omitted, ", ")+" from "+pagePath+"]", 500)
			if len([]rune(notice))+2 > limit {
				return truncateHelperRunes(notice, limit)
			}
		}
		budget := limit
		if notice != "" {
			budget -= len([]rune(notice)) + 2
		}
		content, overflow := helperSelectedContent(sections, allOrder, budget)
		if len(overflow) == 0 {
			if notice == "" {
				return content
			}
			return content + "\n\n" + notice
		}
		added := false
		for _, heading := range overflow {
			if !slices.Contains(omitted, heading) {
				omitted = append(omitted, heading)
				added = true
			}
		}
		if !added {
			if notice == "" {
				return truncateHelperRunes(content, limit)
			}
			return content + "\n\n" + notice
		}
	}
	return ""
}

func helperSelectedContent(sections []helperMarkdownSection, order []int, budget int) (string, []string) {
	var out strings.Builder
	var overflow []string
	for _, i := range order {
		section := sections[i]
		text := strings.TrimSpace(section.text)
		separator := 0
		if out.Len() > 0 {
			separator = 2
		}
		remaining := budget - len([]rune(out.String())) - separator
		if remaining <= 0 {
			overflow = append(overflow, section.heading)
			continue
		}
		if len([]rune(text)) > remaining {
			text = helperParagraphPrefix(text, remaining)
			overflow = append(overflow, section.heading)
		}
		if text == "" {
			continue
		}
		if out.Len() > 0 {
			out.WriteString("\n\n")
		}
		out.WriteString(text)
	}
	return out.String(), overflow
}

func splitHelperMarkdownSections(markdown string) []helperMarkdownSection {
	var sections []helperMarkdownSection
	var current *helperMarkdownSection
	fenceChar := byte(0)
	fenceSize := 0
	for _, line := range strings.Split(markdown, "\n") {
		trimmed := strings.TrimLeft(line, " \t")
		indent := len(line) - len(trimmed)
		if fenceChar != 0 {
			if indent <= 3 && strings.HasPrefix(trimmed, strings.Repeat(string(fenceChar), fenceSize)) && strings.Trim(trimmed, string(fenceChar)+" ") == "" {
				fenceChar, fenceSize = 0, 0
			}
			if current != nil {
				current.text += "\n" + line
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
				if current != nil {
					current.text += "\n" + line
				}
				continue
			}
		}
		if indent < 4 {
			if match := helperMarkdownHeading.FindStringSubmatch(trimmed); match != nil {
				heading := strings.TrimSpace(match[2])
				anchor := ""
				if attrs := helperMarkdownHeadingAttrs.FindStringSubmatch(heading); attrs != nil {
					heading = strings.TrimSpace(strings.TrimSuffix(heading, helperMarkdownHeadingAttrs.FindString(heading)))
					if id := helperMarkdownExplicitID.FindStringSubmatch(attrs[1]); id != nil {
						anchor = id[1]
					}
				}
				sections = append(sections, helperMarkdownSection{heading: heading, anchor: anchor, text: strings.TrimSpace(match[1] + " " + heading), level: len(match[1])})
				current = &sections[len(sections)-1]
				continue
			}
		}
		if current != nil {
			current.text += "\n" + line
		} else if strings.TrimSpace(line) != "" {
			sections = append(sections, helperMarkdownSection{heading: "Introduction", text: line})
			current = &sections[len(sections)-1]
		}
	}
	return sections
}

func helperSectionMatches(section helperMarkdownSection, hints []string) bool {
	heading, text := helperSectionMatch(section, hints)
	return heading || text
}

var helperCommonWords = map[string]struct{}{
	"what": {}, "does": {}, "with": {}, "this": {}, "that": {}, "from": {}, "have": {}, "which": {}, "when": {}, "your": {}, "agent": {}, "agents": {},
}

func helperSectionMatch(section helperMarkdownSection, hints []string) (bool, bool) {
	heading := strings.ToLower(section.heading)
	body := strings.ToLower(section.text)
	headingMatch := false
	bodyMatches := 0
	for _, hint := range hints {
		for _, word := range helperWords(hint) {
			if len([]rune(word)) < 4 {
				continue
			}
			if _, common := helperCommonWords[word]; common {
				continue
			}
			if strings.Contains(heading, word) {
				headingMatch = true
			}
			if strings.Contains(body, word) {
				bodyMatches++
			}
		}
	}
	return headingMatch, bodyMatches >= 2
}

func helperWords(value string) []string {
	var words []string
	for _, field := range strings.Fields(strings.ToLower(value)) {
		word := strings.TrimFunc(field, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
		if word != "" {
			words = append(words, word)
		}
	}
	return words
}

func helperSlug(value string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(value) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '-' {
			b.WriteRune(r)
		} else if unicode.IsSpace(r) && b.Len() > 0 && !strings.HasSuffix(b.String(), "-") {
			b.WriteByte('-')
		}
	}
	return strings.Trim(b.String(), "-")
}

func anyHelperSelected(values []bool) bool {
	for _, value := range values {
		if value {
			return true
		}
	}
	return false
}

func helperParagraphPrefix(value string, limit int) string {
	runes := []rune(value)
	if limit >= len(runes) {
		return value
	}
	cut := string(runes[:limit])
	if boundary := strings.LastIndex(cut, "\n\n"); boundary > 0 {
		return strings.TrimSpace(cut[:boundary])
	}
	if boundary := strings.LastIndex(cut, "\n"); boundary > 0 {
		return strings.TrimSpace(cut[:boundary])
	}
	return ""
}
