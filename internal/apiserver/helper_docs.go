package apiserver

import (
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"unicode"

	html "golang.org/x/net/html"
)

func (s *Server) helperDocsPage(reference string) (string, []helperDocPage, error) {
	pagePath, anchor, ok := parseHelperDocsReference(reference)
	if !ok {
		return "", nil, fmt.Errorf("docs page must be a built-in /docs/ page with an optional anchor")
	}
	root, err := os.OpenRoot(s.docsDir)
	if err != nil {
		return "", nil, fmt.Errorf("built-in documentation is unavailable")
	}
	defer root.Close()
	rel := strings.TrimPrefix(pagePath, "/docs/")
	if rel == "" {
		rel = "index.html"
	} else {
		rel = path.Join(rel, "index.html")
	}
	file, err := root.Open(rel)
	if err != nil {
		return "", nil, fmt.Errorf("built-in documentation page was not found")
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, 2<<20))
	if err != nil {
		return "", nil, fmt.Errorf("reading built-in documentation failed")
	}
	doc, err := html.Parse(strings.NewReader(string(data)))
	if err != nil {
		return "", nil, fmt.Errorf("parsing built-in documentation failed")
	}
	target := doc
	if anchor != "" {
		target = findHelperAnchor(doc, anchor)
		if target == nil {
			if main := findHelperMain(doc); main != nil {
				target = main
			}
		}
	} else if main := findHelperMain(doc); main != nil {
		target = main
	}
	section := strings.TrimSpace(helperHTMLText(target))
	if anchor != "" && isHelperHeading(target) {
		section = helperHTMLHeadingSection(target)
	}
	return section, s.helperOtherDocs(), nil
}

func isHelperHeading(n *html.Node) bool {
	return n != nil && n.Type == html.ElementNode && len(n.Data) == 2 && n.Data[0] == 'h' && n.Data[1] >= '1' && n.Data[1] <= '6'
}

func helperHTMLHeadingSection(heading *html.Node) string {
	level := heading.Data[1]
	var b strings.Builder
	for node := heading; node != nil; node = node.NextSibling {
		if node != heading && isHelperHeading(node) && node.Data[1] <= level {
			break
		}
		if text := strings.TrimSpace(helperHTMLText(node)); text != "" {
			if b.Len() > 0 {
				b.WriteByte('\n')
			}
			b.WriteString(text)
		}
	}
	return b.String()
}

func parseHelperDocsReference(reference string) (string, string, bool) {
	if !strings.HasPrefix(reference, "/docs/") || strings.ContainsAny(reference, "?%\\") {
		return "", "", false
	}
	parts := strings.SplitN(strings.TrimPrefix(reference, "/docs/"), "#", 2)
	page := parts[0]
	if strings.Contains(page, ".") || strings.Contains(page, "..") || strings.Contains(page, "//") {
		return "", "", false
	}
	if page != "" && !strings.HasSuffix(page, "/") {
		page += "/"
	}
	for _, r := range page {
		if !(unicode.IsLetter(r) || unicode.IsDigit(r) || r == '/' || r == '-' || r == '_') {
			return "", "", false
		}
	}
	anchor := ""
	if len(parts) == 2 {
		anchor = parts[1]
		if anchor == "" {
			return "", "", false
		}
		for _, r := range anchor {
			if !(unicode.IsLetter(r) || unicode.IsDigit(r) || r == '-' || r == '_') {
				return "", "", false
			}
		}
	}
	return "/docs/" + page, anchor, true
}

func findHelperAnchor(n *html.Node, anchor string) *html.Node {
	if n.Type == html.ElementNode {
		for _, attr := range n.Attr {
			if attr.Key == "id" && attr.Val == anchor {
				return n
			}
		}
	}
	for child := n.FirstChild; child != nil; child = child.NextSibling {
		if found := findHelperAnchor(child, anchor); found != nil {
			return found
		}
	}
	return nil
}

func findHelperMain(n *html.Node) *html.Node {
	if n.Type == html.ElementNode && n.Data == "main" {
		return n
	}
	for child := n.FirstChild; child != nil; child = child.NextSibling {
		if found := findHelperMain(child); found != nil {
			return found
		}
	}
	return nil
}

func helperHTMLText(n *html.Node) string {
	var b strings.Builder
	var walk func(*html.Node, bool)
	walk = func(node *html.Node, inPre bool) {
		if node.Type == html.ElementNode && (node.Data == "script" || node.Data == "style" || node.Data == "nav") {
			return
		}
		if node.Type == html.TextNode {
			text := node.Data
			if !inPre {
				text = strings.TrimSpace(text)
			}
			if text != "" {
				if !inPre && b.Len() > 0 && b.String()[b.Len()-1] != '\n' && b.String()[b.Len()-1] != '\t' {
					b.WriteByte(' ')
				}
				b.WriteString(text)
			}
		}
		if node.Type == html.ElementNode && (node.Data == "p" || node.Data == "li" || node.Data == "tr" || node.Data == "pre" || strings.HasPrefix(node.Data, "h") && len(node.Data) == 2) && b.Len() > 0 {
			last := b.String()[b.Len()-1]
			if last != '\n' {
				b.WriteByte('\n')
			}
		}
		if node.Type == html.ElementNode && (node.Data == "td" || node.Data == "th") && b.Len() > 0 {
			last := b.String()[b.Len()-1]
			if last != '\n' {
				b.WriteByte('\t')
			}
		}
		if node.Type == html.ElementNode && node.Data == "br" {
			b.WriteByte('\n')
		}
		childInPre := inPre || node.Type == html.ElementNode && node.Data == "pre"
		for child := node.FirstChild; child != nil; child = child.NextSibling {
			walk(child, childInPre)
		}
		if node.Type == html.ElementNode && (node.Data == "p" || node.Data == "li" || node.Data == "tr" || node.Data == "pre") && b.Len() > 0 && b.String()[b.Len()-1] != '\n' {
			b.WriteByte('\n')
		}
	}
	walk(n, false)
	return b.String()
}

func (s *Server) helperOtherDocs() []helperDocPage {
	s.helperDocsPagesOnce.Do(func() {
		s.helperDocsPages = s.loadHelperOtherDocs()
	})
	return append([]helperDocPage(nil), s.helperDocsPages...)
}

func (s *Server) loadHelperOtherDocs() []helperDocPage {
	var pages []helperDocPage
	_ = filepath.WalkDir(s.docsDir, func(file string, entry os.DirEntry, err error) error {
		if err != nil || len(pages) >= 500 {
			return nil
		}
		if entry.IsDir() || entry.Name() != "index.html" {
			return nil
		}
		rel, err := filepath.Rel(s.docsDir, file)
		if err != nil {
			return nil
		}
		data, err := os.ReadFile(file)
		if err != nil {
			return nil
		}
		doc, err := html.Parse(strings.NewReader(string(data)))
		if err != nil {
			return nil
		}
		title := helperHTMLTitle(doc)
		if title == "" {
			return nil
		}
		urlPath := "/docs/" + strings.TrimSuffix(filepath.ToSlash(filepath.Dir(rel)), ".") + "/"
		if urlPath == "/docs/./" || urlPath == "/docs//" {
			urlPath = "/docs/"
		}
		pages = append(pages, helperDocPage{Title: truncateHelperRunes(title, 120), Path: urlPath})
		return nil
	})
	return pages
}

func helperHTMLTitle(n *html.Node) string {
	if n.Type == html.ElementNode && n.Data == "title" {
		return strings.TrimSpace(helperHTMLText(n))
	}
	for child := n.FirstChild; child != nil; child = child.NextSibling {
		if title := helperHTMLTitle(child); title != "" {
			return title
		}
	}
	return ""
}
