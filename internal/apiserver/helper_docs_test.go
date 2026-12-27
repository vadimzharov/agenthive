package apiserver

import (
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestHelperDocsPageUsesOnlyBuiltInHTMLAndOptionalAnchor(t *testing.T) {
	root := t.TempDir()
	pageDir := filepath.Join(root, "use", "agents")
	if err := os.MkdirAll(pageDir, 0o755); err != nil {
		t.Fatal(err)
	}
	page := `<html><head><title>Agents</title></head><body><nav>Navigation</nav><main><h1>Agents</h1><h2 id="tasks">Tasks</h2><p>Built-in text.</p><ul><li>First task</li><li>Second task</li></ul><table><tbody><tr><th>Name</th><th>Value</th></tr><tr><td>Guide</td><td>Tasks</td></tr></tbody></table><pre><code>first line<br/>  indented line</code></pre><h2 id="other">Other section</h2><p>Other text.</p></main></body></html>`
	if err := os.WriteFile(filepath.Join(pageDir, "index.html"), []byte(page), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "llms.txt"), []byte("AgentHive\n\n- [Agents](use/agents.md) — Manage agents and their tasks.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	s := &Server{docsDir: root}
	section, pages, err := s.helperDocsPage("/docs/use/agents/#tasks")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(section, "Tasks\nBuilt-in text.\nFirst task\nSecond task") || strings.Contains(section, "Other section") || strings.Contains(section, "Navigation") {
		t.Fatalf("anchor section = %q", section)
	}
	if !strings.Contains(section, "Name\tValue") || !strings.Contains(section, "Guide\tTasks") || !strings.Contains(section, "first line\n  indented line") {
		t.Fatalf("anchor section lost table or code formatting: %q", section)
	}
	wholePage, _, err := s.helperDocsPage("/docs/use/agents/#renamed-anchor")
	if err != nil || !strings.Contains(wholePage, "Other section\nOther text.") || strings.Contains(wholePage, "Navigation") {
		t.Fatalf("missing anchor page fallback = %q, %v", wholePage, err)
	}
	if len(pages) != 1 || pages[0].Title != "Agents" || pages[0].Description != "Manage agents and their tasks." || pages[0].Path != "use/agents.md" {
		t.Fatalf("other docs = %#v", pages)
	}
	if err := os.WriteFile(filepath.Join(pageDir, "index.html"), []byte(`<html><head><title>Changed</title></head><body><main>Changed</main></body></html>`), 0o644); err != nil {
		t.Fatal(err)
	}
	if cached := s.helperOtherDocs(); len(cached) != 1 || cached[0].Title != "Agents" {
		t.Fatalf("cached docs pages = %#v; want original title", cached)
	}
	if _, _, err := s.helperDocsPage("/docs/../../outside/"); err == nil {
		t.Fatal("traversal path was accepted")
	}
	if _, _, err := s.helperDocsPage("/docs/use/missing/#tasks"); err == nil {
		t.Fatal("missing page was accepted")
	}
}

func TestHelperDocsPageListParsesLLMSAndFallsBackWithoutMovedPages(t *testing.T) {
	index := "" +
		"- [Browser](use/capabilities/browser.md) — Configure browser access.\n" +
		"- [Moved page](old-page.md) — Moved to the new guide.\n" +
		"- [Bad path](../private.md) — Ignore this.\n" +
		"- [Bad format](/root.md) — Ignore this.\n"
	got := parseHelperLLMSIndex(index)
	if len(got) != 1 || got[0].Title != "Browser" || got[0].Description != "Configure browser access." || got[0].Path != "use/capabilities/browser.md" {
		t.Fatalf("parsed pages = %#v", got)
	}

	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "use"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "use", "guide.md"), []byte("# Guide\n\nA useful page.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "use", "old.md"), []byte("# Moved old page\n\nMoved to the guide.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "llms.txt"), []byte("not a valid index\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	s := &Server{docsDir: root}
	pages := s.loadHelperOtherDocs()
	if len(pages) != 1 || pages[0].Title != "Guide" || pages[0].Description != "A useful page." || pages[0].Path != "use/guide.md" {
		t.Fatalf("fallback pages = %#v", pages)
	}
	if err := os.Remove(filepath.Join(root, "llms.txt")); err != nil {
		t.Fatal(err)
	}
	if pages := (&Server{docsDir: root}).loadHelperOtherDocs(); len(pages) != 1 || pages[0].Path != "use/guide.md" {
		t.Fatalf("missing-index fallback pages = %#v", pages)
	}
	if _, _, err := s.helperDocsPageLimit("/docs/use/not-a-doc-page/", 100, "capability"); err == nil {
		t.Fatal("capability reference to a missing built-in docs page was accepted")
	}
}

func TestHelperDocsMarkdownIndexPathOpensThroughHelper(t *testing.T) {
	root := t.TempDir()
	pageDir := filepath.Join(root, "use")
	if err := os.MkdirAll(pageDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "llms.txt"), []byte("- [Agents](use/agents.md) — Manage agents.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pageDir, "agents.md"), []byte("# Agents\n\n## Tasks\n\nRun a task.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	s := &Server{docsDir: root}
	section, pages, err := s.helperDocsPage("/docs/use/agents/#tasks")
	if err != nil || !strings.Contains(section, "Run a task") {
		t.Fatalf("indexed Markdown page = %q, %v", section, err)
	}
	if len(pages) != 1 || pages[0].Path != "use/agents.md" {
		t.Fatalf("index pages = %#v", pages)
	}
	joined, err := url.JoinPath("https://agenthive.example/docs", pages[0].Path)
	if err != nil || joined != "https://agenthive.example/docs/use/agents.md" {
		t.Fatalf("listed path URL = %q, %v", joined, err)
	}
	listedFile, err := os.Open(filepath.Join(root, filepath.FromSlash(pages[0].Path)))
	if err != nil {
		t.Fatalf("listed Markdown file cannot be opened: %v", err)
	}
	_ = listedFile.Close()
}
