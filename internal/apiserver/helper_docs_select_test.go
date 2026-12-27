package apiserver

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestEveryDocsLinkAnchorResolvesInSourceMarkdown(t *testing.T) {
	links, err := os.ReadFile(filepath.Join("..", "..", "web", "src", "lib", "docsLinks.js"))
	if err != nil {
		t.Fatal(err)
	}
	linkPattern := regexp.MustCompile(`"/docs/([^"#]+)#([^" ]+)"`)
	matches := linkPattern.FindAllStringSubmatch(string(links), -1)
	if len(matches) < 20 {
		t.Fatalf("found only %d anchored docs links", len(matches))
	}
	for _, match := range matches {
		rel := strings.TrimSuffix(match[1], "/") + ".md"
		data, err := os.ReadFile(filepath.Join("..", "..", "docs", filepath.FromSlash(rel)))
		if err != nil {
			t.Errorf("anchor %q source %q: %v", match[2], rel, err)
			continue
		}
		found := false
		for _, section := range splitHelperMarkdownSections(string(data)) {
			if section.anchor == match[2] || helperSlug(section.heading) == match[2] {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("anchor #%s not found in docs/%s", match[2], rel)
		}
	}
}

func TestMarkdownCodeHeadingsDoNotSplitSections(t *testing.T) {
	markdown := "## Real section\n\n```sh\n# Shell comment\n~~~\n# Still code\n~~~\n```\n\n    ## Indented code heading\n\nReal text.\n## Next section\n\nNext text.\n"
	sections := splitHelperMarkdownSections(markdown)
	if len(sections) != 2 || sections[0].heading != "Real section" || sections[1].heading != "Next section" {
		t.Fatalf("sections = %#v", sections)
	}
	if !strings.Contains(sections[0].text, "# Shell comment") || !strings.Contains(sections[0].text, "## Indented code heading") || !strings.Contains(sections[0].text, "Real text.") {
		t.Fatalf("code content was lost from section: %q", sections[0].text)
	}
}

func TestAnchoredSectionIncludesSubsectionsUntilNextPeer(t *testing.T) {
	markdown := "## Capability detail {#capability-detail}\n\nOverview.\n### Fleet settings\n\nResources apply to agents.\n#### Defaults\n\nReset returns defaults.\n## Other capability\n\nOther text.\n"
	selected := selectHelperMarkdown(markdown, "capability-detail", "/docs/admin/harness-page.md", nil)
	for _, expected := range []string{"Overview.", "Fleet settings", "Resources apply", "Defaults", "Reset returns defaults"} {
		if !strings.Contains(selected, expected) {
			t.Errorf("anchored section omitted %q: %q", expected, selected)
		}
	}
	// With the fix, non-matching sections fill remaining space when they fit.
	// Since this markdown is short, "Other text" is included.
	if !strings.Contains(selected, "Other text.") {
		t.Fatalf("non-matching section should fill remaining space: %q", selected)
	}
	// Verify the anchored section comes first
	if strings.Index(selected, "Overview.") > strings.Index(selected, "Other text.") {
		t.Fatalf("anchored section should precede non-matching section: %q", selected)
	}
}

func TestSelectHelperMarkdownNeverExceedsSmallRuneLimit(t *testing.T) {
	markdown := "## A\n\nA.\n## B\n\nB.\n"
	for _, limit := range []int{0, 1, 12, 48} {
		selected := selectHelperMarkdownLimit(markdown, "", "/docs/page.md", limit, []string{"A", "B"})
		if got := utf8.RuneCountInString(selected); got > limit {
			t.Errorf("limit %d produced %d runes: %q", limit, got, selected)
		}
	}
	selected := selectHelperMarkdownLimit("## A\n\n"+strings.Repeat("word ", 20)+"\n\n## B\n\nB text.\n", "", "/docs/page.md", 48, []string{"A", "B"})
	if got := utf8.RuneCountInString(selected); got > 48 {
		t.Fatalf("49-rune edge exceeded limit: %d", got)
	}
}

func TestQuestionMatchesPrecedeContextAndCommonWordsAreIgnored(t *testing.T) {
	markdown := "## Dockerfile configuration\n\nOnly the Dockerfile context is here.\n## Browser policy\n\nBrowser isolation applies per agent.\n"
	selected := selectHelperMarkdownRanked(markdown, "", "/docs/page.md", 1000, "where does browser isolation apply", []string{"Dockerfile"})
	questionAt := strings.Index(selected, "## Browser policy")
	contextAt := strings.Index(selected, "## Dockerfile configuration")
	if questionAt < 0 || contextAt < 0 || questionAt > contextAt {
		t.Fatalf("question section should come before context section: %q", selected)
	}
	if heading, body := helperSectionMatch(helperMarkdownSection{heading: "General", text: "General settings"}, []string{"what does this agent have with your settings"}); heading || body {
		t.Fatalf("common words matched a section: heading=%v body=%v", heading, body)
	}
}

func TestHelperSlugMatchesDocsSiteAnchorsForRealHeadings(t *testing.T) {
	for _, tc := range []struct{ file, heading, anchor string }{
		{"admin/network.md", "Built-in presets", "built-in-presets"},
		{"admin/network.md", "Agent egress: Open and Restricted", "agent-egress-open-and-restricted"},
		{"reference/egress-preset.md", "Built-in presets", "built-in-presets"},
	} {
		data, err := os.ReadFile(filepath.Join("..", "..", "docs", filepath.FromSlash(tc.file)))
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, section := range splitHelperMarkdownSections(string(data)) {
			if section.heading == tc.heading {
				found = true
				if got := helperSlug(section.heading); got != tc.anchor {
					t.Errorf("%s heading %q slug = %q, want docs-site anchor %q", tc.file, tc.heading, got, tc.anchor)
				}
			}
		}
		if !found {
			t.Errorf("heading %q not found in docs/%s", tc.heading, tc.file)
		}
	}
}

func TestSelectHelperMarkdownUsesAnchorAndMatchingSections(t *testing.T) {
	markdown := "# Browser\n\nGeneral browser setup.\n\n## Fleet settings\n\nSet browser mode to enabled.\n\n## Troubleshooting\n\nRestart the browser pod.\n"
	selected := selectHelperMarkdown(markdown, "fleet-settings", "/docs/use/capabilities/browser.md", nil)
	// With the fix, non-matching sections fill remaining space when they fit.
	// The anchor section (Fleet settings) comes first, then remaining sections.
	if !strings.Contains(selected, "Set browser mode to enabled") || !strings.Contains(selected, "Restart the browser pod") {
		t.Fatalf("anchor selection should include all sections that fit: %q", selected)
	}
	// Matching section should come before non-matching ones
	if strings.Index(selected, "Set browser mode") > strings.Index(selected, "Restart the browser pod") {
		t.Fatalf("anchor section should precede non-matching section: %q", selected)
	}
	selected = selectHelperMarkdown(markdown, "", "/docs/use/capabilities/browser.md", []string{"what should I set for browser capability fleet settings"})
	if !strings.Contains(selected, "Set browser mode to enabled") || !strings.Contains(selected, "Restart the browser pod") {
		t.Fatalf("hint selection should include all sections that fit: %q", selected)
	}
	selected = selectHelperMarkdown(markdown, "fleet-settings", "/docs/use/capabilities/browser.md", []string{"troubleshooting browser pod"})
	if strings.Index(selected, "Set browser mode") < 0 || strings.Index(selected, "Set browser mode") > strings.Index(selected, "Restart the browser pod") {
		t.Fatalf("anchor section should precede matching section: %q", selected)
	}
}

func TestSelectHelperMarkdownReportsOmittedSectionsAndRespectsRuneLimit(t *testing.T) {
	markdown := "# Intro\n\n" + strings.Repeat("界", maxHelperDocsCharacters+200) + "\n\n## Later heading\n\nLater text.\n"
	selected := selectHelperMarkdown(markdown, "", "/docs/long.md", []string{"intro"})
	if utf8.RuneCountInString(selected) > maxHelperDocsCharacters {
		t.Fatalf("selected text has %d runes", utf8.RuneCountInString(selected))
	}
	if !utf8.ValidString(selected) || !strings.Contains(selected, "Documentation omitted") || !strings.Contains(selected, "/docs/long.md") {
		t.Fatalf("selection lacks valid omission note: %q", selected[len(selected)-min(len(selected), 160):])
	}
}

func TestSelectHelperMarkdownFindsApiKeyValueSection(t *testing.T) {
	markdown := "# API keys\n\nAn API key lets a program use AgentHive.\n\n## Create a key and see its value\n\n1. Open **API keys** and click **Create key**.\n2. Give it a **Name**.\n3. Click **Create key**, then **Copy**.\n\n**Copy the key value before you close the window.** AgentHive shows the key value only once, at creation, and can't show it again.\n\n## Use a key\n\nUse the key in your script.\n\n## Keep keys safe\n\nStore keys like passwords.\n\n## Replace or revoke a key\n\nRevoke stops a key immediately.\n"
	selected := selectHelperMarkdownRanked(markdown, "", "/docs/use/api-keys.md", 10000, "When can I see an API key value?", []string{"api-keys/list"})
	if !strings.Contains(selected, "once") || !strings.Contains(selected, "creation") {
		t.Fatalf("value question should select Create a key section: %q", selected)
	}
	if strings.Contains(selected, "Documentation omitted: headings Create a key and see") {
		t.Fatalf("Create a key and see its value should not be omitted: %q", selected)
	}
	// Verify the revoke question still works
	selected = selectHelperMarkdownRanked(markdown, "", "/docs/use/api-keys.md", 10000, "How do I revoke an API key?", []string{"api-keys/list"})
	if !strings.Contains(selected, "Revoke stops") {
		t.Fatalf("revoke question should select Replace or revoke section: %q", selected)
	}
}

func TestCapabilityAndCurrentPageTextsShareExactLimit(t *testing.T) {
	capability := strings.Repeat("c", maxHelperDocsCharacters*3/5)
	pageBudget := helperDocsPageBudget(capability)
	if pageBudget != maxHelperDocsCharacters-len([]rune(capability))-2 {
		t.Fatalf("page budget = %d", pageBudget)
	}
	page := selectHelperMarkdownLimit("# Current\n\n"+strings.Repeat("p", maxHelperDocsCharacters), "", "/docs/admin/harness-page.md", pageBudget, []string{"current"})
	combined := capability + "\n\n" + page
	if len([]rune(combined)) > maxHelperDocsCharacters {
		t.Fatalf("combined documentation has %d runes", len([]rune(combined)))
	}
	if !strings.Contains(page, "Documentation omitted") {
		t.Fatal("truncated current page omitted its notice")
	}
}
