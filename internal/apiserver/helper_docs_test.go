package apiserver

import (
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
	page := `<html><head><title>Agents</title></head><body><nav>Navigation</nav><main><h1>Agents</h1><section id="tasks"><h2>Tasks</h2><p>Built-in text.</p></section><p>Other section.</p></main></body></html>`
	if err := os.WriteFile(filepath.Join(pageDir, "index.html"), []byte(page), 0o644); err != nil {
		t.Fatal(err)
	}
	s := &Server{docsDir: root}
	section, pages, err := s.helperDocsPage("/docs/use/agents/#tasks")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(section, "Tasks Built-in text.") || strings.Contains(section, "Other section") || strings.Contains(section, "Navigation") {
		t.Fatalf("anchor section = %q", section)
	}
	if len(pages) != 1 || pages[0].Title != "Agents" || pages[0].Path != "/docs/use/agents/" {
		t.Fatalf("other docs = %#v", pages)
	}
	if _, _, err := s.helperDocsPage("/docs/../../outside/"); err == nil {
		t.Fatal("traversal path was accepted")
	}
}
