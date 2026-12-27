package apiserver

import (
	"os"
	"path/filepath"
	"testing"
)

func TestValidateHelperAnswerLinksDropsMissingPages(t *testing.T) {
	root := t.TempDir()
	// Create real docs pages so filepath.WalkDir finds them
	os.MkdirAll(filepath.Join(root, "use", "agents"), 0755)
	os.MkdirAll(filepath.Join(root, "use", "api-keys"), 0755)
	os.WriteFile(filepath.Join(root, "use", "agents", "index.md"), []byte("# Agents\n\nAgents page.\n"), 0644)
	os.WriteFile(filepath.Join(root, "use", "api-keys", "index.md"), []byte("# API keys\n\nAPI keys page.\n"), 0644)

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
			name:  "missing page bare path replaced with the documentation",
			input: "The page is /docs/use/reference/agent-options/.",
			want:  "The page is the documentation.",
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

func TestValidateHelperAnswerLinksDoesNotDamageExternalURLs(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "use", "agents"), 0755)
	os.WriteFile(filepath.Join(root, "use", "agents", "index.md"), []byte("# Agents\n"), 0644)

	s := &Server{docsDir: root}

	for _, tc := range []struct {
		name, input, want string
	}{
		{
			name:  "external URL with /docs/ path kept intact",
			input: "See https://kubernetes.io/docs/concepts/overview/ now",
			want:  "See https://kubernetes.io/docs/concepts/overview/ now",
		},
		{
			name:  "Markdown link to external site kept",
			input: "[k](https://kubernetes.io/docs/concepts/)",
			want:  "[k](https://kubernetes.io/docs/concepts/)",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := s.validateHelperAnswerLinks(tc.input); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestValidateHelperAnswerLinksBarePathWithBackticks(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "use", "agents"), 0755)
	os.WriteFile(filepath.Join(root, "use", "agents", "index.md"), []byte("# Agents\n"), 0644)

	s := &Server{docsDir: root}

	for _, tc := range []struct {
		name, input, want string
	}{
		{
			name:  "backtick path to missing page becomes the documentation",
			input: "Read `/docs/use/none/` first",
			want:  "Read `the documentation` first",
		},
		{
			name:  "bare path ending with dot",
			input: "Read /docs/use/none/.",
			want:  "Read the documentation.",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := s.validateHelperAnswerLinks(tc.input); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}
