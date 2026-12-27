package apiserver

import (
	"os"
	"path/filepath"
	"testing"
)

func TestValidateHelperAnswerLinksDropsMissingPages(t *testing.T) {
	root := t.TempDir()
	// Create a real docs page
	os.WriteFile(filepath.Join(root, "use", "agents", "index.md"), nil, 0)
	os.WriteFile(filepath.Join(root, "use", "api-keys", "index.md"), nil, 0)
	// Create llms.txt so loadHelperOtherDocs finds the pages
	os.MkdirAll(filepath.Join(root, "use", "agents"), 0755)
	os.MkdirAll(filepath.Join(root, "use", "api-keys"), 0755)
	os.WriteFile(filepath.Join(root, "use", "agents", "index.md"), []byte("# Agents\n\nAgents page.\n"), 0644)
	os.WriteFile(filepath.Join(root, "use", "api-keys", "index.md"), []byte("# API keys\n\nAPI keys page.\n"), 0644)
	os.WriteFile(filepath.Join(root, "llms.txt"), []byte("- [Agents](use/agents/index.md) — Agents page\n- [API keys](use/api-keys/index.md) — API keys page\n"), 0644)

	s := &Server{docsDir: root}

	for _, tc := range []struct {
		name, input, want string
	}{
		{
			name:  "existing page link kept",
			input: "See [Agents](/docs/use/agents/) for details.",
			want:  "See [Agents](/docs/use/agents/) for details.",
		},
		{
			name:  "missing page link becomes plain text",
			input: "See [Agent options](/docs/use/reference/agent-options/) for details.",
			want:  "See Agent options for details.",
		},
		{
			name:  "missing page bare path removed",
			input: "The page is /docs/use/reference/agent-options/.",
			want:  "The page is .",
		},
		{
			name:  "existing page bare path kept",
			input: "The page is /docs/use/agents/.",
			want:  "The page is /docs/use/agents/.",
		},
		{
			name:  "existing page with .md form kept",
			input: "See [API keys](/docs/use/api-keys.md) for details.",
			want:  "See [API keys](/docs/use/api-keys.md) for details.",
		},
		{
			name:  "missing page with .md form becomes plain text",
			input: "See [Guide](/docs/use/reference/agent-options.md) for details.",
			want:  "See Guide for details.",
		},
		{
			name:  "code block links left unchanged",
			input: "```\n[link](/docs/use/reference/missing/)\n```",
			want:  "```\n[link](/docs/use/reference/missing/)\n```",
		},
		{
			name:  "existing page with anchor kept",
			input: "See [Agents](/docs/use/agents/#some-section) for details.",
			want:  "See [Agents](/docs/use/agents/#some-section) for details.",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := s.validateHelperAnswerLinks(tc.input); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestValidateHelperAnswerLinksEmptyDocsDir(t *testing.T) {
	s := &Server{docsDir: ""}
	input := "See [Agents](/docs/use/agents/) and [Missing](/docs/use/reference/missing/)."
	if got := s.validateHelperAnswerLinks(input); got != input {
		t.Fatalf("empty docsDir should leave answer unchanged: %q", got)
	}
}
