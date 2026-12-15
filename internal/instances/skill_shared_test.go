package instances

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/vadimzharov/agenthive/charts"
	k8syaml "sigs.k8s.io/yaml"
)

// sharedBlockMarker matches <!-- shared:name --> and <!-- /shared:name -->.
var sharedBlockMarker = regexp.MustCompile(`<!--\s*(/?)shared:([\w-]+)\s*-->`)

// extractSharedBlocks extracts all marked shared blocks from a skill's content.
// Returns a map from block name to the text between the open and close markers.
// Also validates that markers are properly paired and not nested.
func extractSharedBlocks(content string) (map[string]string, []string, []string, error) {
	blocks := make(map[string]string)
	var names []string
	var errs []string

	matches := sharedBlockMarker.FindAllStringSubmatchIndex(content, -1)
	if matches == nil {
		return blocks, names, errs, nil
	}

	// Stack-based validation for proper pairing and no nesting.
	type stackEntry struct {
		name   string
		openPos int
	}
	var stack []stackEntry

	for _, match := range matches {
		closing := content[match[2]:match[3]] == "/"
		name := content[match[4]:match[5]]

		if closing {
			if len(stack) == 0 {
				errs = append(errs, fmt.Sprintf("unclosed close marker <!-- /shared:%s --> without open", name))
				continue
			}
			top := stack[len(stack)-1]
			if top.name != name {
				errs = append(errs, fmt.Sprintf("marker mismatch: opened %q at pos %d, closed %q", top.name, top.openPos, name))
				continue
			}
			stack = stack[:len(stack)-1]
			// Extract content between open marker end and close marker start.
			openEnd := match[0] - (match[2] - match[0]) // position after the open marker
			// Find the actual open marker's end position.
			// The open marker text is content[match[0]:match[1]] for the full match,
			// but we need the end of the opening tag.
			// Let's recalculate: the opening marker is the one we pushed.
			// We need to find its end position.
			// Actually, let's simplify: scan for the content between markers.
			// We know the open marker was at top.openPos (which is match[0] for that match).
			// Let's use a different approach.
			_ = openEnd
		} else {
			if len(stack) > 0 && stack[len(stack)-1].name == name {
				errs = append(errs, fmt.Sprintf("nested marker %q", name))
				continue
			}
			stack = append(stack, stackEntry{name: name, openPos: match[0]})
		}
	}

	if len(stack) > 0 {
		for _, e := range stack {
			errs = append(errs, fmt.Sprintf("unclosed open marker <!-- shared:%s -->", e.name))
		}
	}

	if len(errs) > 0 {
		return blocks, names, errs, nil
	}

	// Now extract block content: for each name, find content between markers.
	// We need a second pass that properly extracts content.
	seen := make(map[string]bool)
	for _, match := range matches {
		closing := content[match[2]:match[3]] == "/"
		name := content[match[4]:match[5]]

		if !closing && !seen[name] {
			seen[name] = true
			openEnd := match[1] // end of open marker
			// Find the corresponding close marker.
			closePattern := "<!-- /shared:" + name + " -->"
			closeIdx := strings.Index(content[openEnd:], closePattern)
			if closeIdx == -1 {
				errs = append(errs, fmt.Sprintf("no close marker for %q", name))
				continue
			}
			blockContent := content[openEnd : openEnd+closeIdx]
			// Trim leading/trailing whitespace for comparison.
			blocks[name] = strings.TrimSpace(blockContent)
			names = append(names, name)
		}
	}

	sort.Strings(names)
	return blocks, names, errs, nil
}

// repoRoot returns the repository root directory. It uses GOROOT-relative
// path resolution via the module cache, or falls back to the build-dir's
// ancestor. In a `go test` run the source is compiled from the module root.
func repoRoot(t *testing.T) string {
	// The test binary is built from the module. Find the repo root by looking
	// for go.mod in ancestor directories of the current working directory.
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for dir := cwd; ; dir = filepath.Dir(dir) {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		if dir == "/" || dir == "." {
			break
		}
	}
	t.Fatal("could not find go.mod walking up from working directory")
	return ""
}

func TestSharedSkillSectionsMatch(t *testing.T) {
	// Read the local skill from the repo root.
	repoRoot := repoRoot(t)
	localContent, err := os.ReadFile(filepath.Join(repoRoot, "skills", "agenthive", "SKILL.md"))
	if err != nil {
		t.Fatalf("read local skill: %v", err)
	}

	// Read the built-in skill from the embedded chart values.yaml.
	chartRaw, err := charts.AgentHiveInstanceFS.ReadFile("agenthive-instance/values.yaml")
	if err != nil {
		t.Fatalf("read chart values.yaml: %v", err)
	}

	var parsed struct {
		Skills map[string]struct {
			Content string `json:"content"`
		} `json:"skills"`
	}
	if err := k8syaml.Unmarshal(chartRaw, &parsed); err != nil {
		t.Fatalf("parse chart values.yaml: %v", err)
	}

	builtinSkill, ok := parsed.Skills["agenthive-access"]
	if !ok {
		t.Fatal("chart values.yaml has no skills.agenthive-access")
	}

	// Extract shared blocks from both.
	localBlocks, localNames, localErrs, _ := extractSharedBlocks(string(localContent))
	if len(localErrs) > 0 {
		for _, e := range localErrs {
			t.Errorf("local skill marker error: %s", e)
		}
	}

	builtinBlocks, builtinNames, builtinErrs, _ := extractSharedBlocks(builtinSkill.Content)
	if len(builtinErrs) > 0 {
		for _, e := range builtinErrs {
			t.Errorf("built-in skill marker error: %s", e)
		}
	}

	if len(localNames) < 5 {
		t.Errorf("local skill has %d shared blocks, want at least 5", len(localNames))
	}
	if len(builtinNames) < 5 {
		t.Errorf("built-in skill has %d shared blocks, want at least 5", len(builtinNames))
	}

	// Check that both have the same set of marker names.
	localSet := make(map[string]bool)
	for _, n := range localNames {
		localSet[n] = true
	}
	builtinSet := make(map[string]bool)
	for _, n := range builtinNames {
		builtinSet[n] = true
	}

	for name := range localSet {
		if !builtinSet[name] {
			t.Errorf("local skill has shared block %q not in built-in skill", name)
		}
	}
	for name := range builtinSet {
		if !localSet[name] {
			t.Errorf("built-in skill has shared block %q not in local skill", name)
		}
	}

	// Compare content of each shared block.
	allNames := make([]string, 0, len(localSet))
	for name := range localSet {
		allNames = append(allNames, name)
	}
	sort.Strings(allNames)

	for _, name := range allNames {
		localText := localBlocks[name]
		builtinText := builtinBlocks[name]
		if localText != builtinText {
			t.Errorf("shared block %q differs between local and built-in skills:\n--- local\n%s\n--- built-in\n%s", name, localText, builtinText)
		}
	}
}

// Test that the local skill file exists and has the expected frontmatter.
func TestLocalSkillFrontmatter(t *testing.T) {
	repoRoot := repoRoot(t)
	content, err := os.ReadFile(filepath.Join(repoRoot, "skills", "agenthive", "SKILL.md"))
	if err != nil {
		t.Fatalf("read local skill: %v", err)
	}

	text := string(content)
	if !strings.HasPrefix(text, "---\nname: agenthive\n") {
		t.Errorf("local skill frontmatter must start with '---\\nname: agenthive\\n', got: %.40q", text)
	}
	if !strings.Contains(text, "description:") {
		t.Error("local skill frontmatter must have a description")
	}
}


