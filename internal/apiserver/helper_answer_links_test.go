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
			name:  "host with a longer ending",
			input: "See https://example.com/docs/x/ now",
			want:  "See https://example.com/docs/x/ now",
		},
		{
			name:  "path before /docs/ on another host",
			input: "[k](https://docs.example.com/en/docs/a/)",
			want:  "[k](https://docs.example.com/en/docs/a/)",
		},
		{
			name:  "host with a port",
			input: "http://localhost:8000/docs/a",
			want:  "http://localhost:8000/docs/a",
		},
		{
			name:  "repository path",
			input: "the file web/docs/readme",
			want:  "the file web/docs/readme",
		},
		{
			name:  "image in the docs",
			input: "![i](/docs/images/x.png)",
			want:  "![i](/docs/images/x.png)",
		},
		{
			name:  "missing page after a sentence",
			input: "Done. /docs/use/none/ x",
			want:  "Done. the documentation x",
		},
		{
			name:  "two missing pages in a row",
			input: "/docs/use/a /docs/use/b",
			want:  "the documentation the documentation",
		},
		{
			name:  "missing page with an anchor",
			input: "(/docs/use/none/#part)",
			want:  "(the documentation)",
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

func TestValidateHelperAnswerLinksRewritesIndexPath(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "use", "capabilities"), 0755)
	os.MkdirAll(filepath.Join(root, "use", "agents"), 0755)
	os.MkdirAll(filepath.Join(root, "index-page"), 0755)
	os.WriteFile(filepath.Join(root, "index.md"), []byte("# Docs\n"), 0644)
	os.WriteFile(filepath.Join(root, "use", "capabilities", "index.md"), []byte("# Capabilities\n"), 0644)
	os.WriteFile(filepath.Join(root, "use", "agents", "index.md"), []byte("# Agents\n"), 0644)
	os.WriteFile(filepath.Join(root, "index-page", "index.md"), []byte("# Index page\n"), 0644)

	s := &Server{docsDir: root}

	for _, tc := range []struct {
		name, input, want string
	}{
		{
			name:  "markdown link index with trailing slash rewritten to folder",
			input: "See [Capabilities](/docs/use/capabilities/index/) for details.",
			want:  "See [Capabilities](/docs/use/capabilities/) for details.",
		},
		{
			name:  "markdown link index without trailing slash rewritten to folder",
			input: "See [Capabilities](/docs/use/capabilities/index) for details.",
			want:  "See [Capabilities](/docs/use/capabilities/) for details.",
		},
		{
			name:  "markdown link index with anchor rewritten to folder",
			input: "See [Capabilities](/docs/use/capabilities/index/#section) for details.",
			want:  "See [Capabilities](/docs/use/capabilities/#section) for details.",
		},
		{
			name:  "bare path index with trailing slash rewritten to folder",
			input: "The page is /docs/use/capabilities/index/.",
			want:  "The page is /docs/use/capabilities/.",
		},
		{
			name:  "bare path index without trailing slash rewritten to folder",
			input: "The page is /docs/use/capabilities/index.",
			want:  "The page is /docs/use/capabilities/.",
		},
		{
			name:  "bare path index with anchor rewritten to folder",
			input: "Go to /docs/use/capabilities/index/#section now.",
			want:  "Go to /docs/use/capabilities/#section now.",
		},
		{
			name:  "index.md form kept unchanged",
			input: "See [Capabilities](/docs/use/capabilities/index.md) for details.",
			want:  "See [Capabilities](/docs/use/capabilities/index.md) for details.",
		},
		{
			name:  "folder form kept unchanged",
			input: "See [Capabilities](/docs/use/capabilities/) for details.",
			want:  "See [Capabilities](/docs/use/capabilities/) for details.",
		},
		{
			name:  "root docs index with trailing slash rewritten",
			input: "See [Docs](/docs/index/) for details.",
			want:  "See [Docs](/docs/) for details.",
		},
		{
			name:  "root docs index without trailing slash rewritten",
			input: "See [Docs](/docs/index) for details.",
			want:  "See [Docs](/docs/) for details.",
		},
		{
			name:  "index-page not rewritten (name contains index but is not exactly index)",
			input: "See [Index page](/docs/index-page/) for details.",
			want:  "See [Index page](/docs/index-page/) for details.",
		},
		{
			name:  "code block index path left unchanged",
			input: "```\n/docs/use/capabilities/index/\n```",
			want:  "```\n/docs/use/capabilities/index/\n```",
		},
		{
			name:  "external URL with index not touched",
			input: "See https://example.com/docs/x/index/ now",
			want:  "See https://example.com/docs/x/index/ now",
		},
		{
			name:  "missing folder index path dropped",
			input: "See [None](/docs/use/none/index/) for details.",
			want:  "See None for details.",
		},
		{
			name:  "bare path missing folder index becomes the documentation",
			input: "The page is /docs/use/none/index/.",
			want:  "The page is the documentation.",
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
