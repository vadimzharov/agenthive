package instances

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/charts"
	"github.com/vadimzharov/agenthive/internal/capabilityseeds"
	k8syaml "sigs.k8s.io/yaml"
)

// claudeSkillPlaceholder matches text that Claude Code replaces with the
// Skill call's arguments when a skill is loaded with arguments: $0, $1, ...
// and $ARGUMENTS. Shell inside skill text must write ${1} instead of $1
// (#1167).
var claudeSkillPlaceholder = regexp.MustCompile(`\$(?:[0-9]|ARGUMENTS)`)

func TestShippedSkillsHaveNoClaudeArgumentPlaceholders(t *testing.T) {
	skills := map[string]string{}

	for _, seed := range capabilityseeds.Seeds() {
		var capability v1alpha1.AgentCapability
		if err := k8syaml.Unmarshal([]byte(seed.YAML), &capability); err != nil {
			t.Fatalf("parse capability seed %s: %v", seed.ID, err)
		}
		if capability.Spec.Skill != nil {
			skills["capability seed "+seed.ID] = capability.Spec.Skill.Content
		}
	}

	chartRaw, err := charts.AgentHiveInstanceFS.ReadFile("agenthive-instance/values.yaml")
	if err != nil {
		t.Fatalf("read chart values.yaml: %v", err)
	}
	var values struct {
		Skills map[string]struct {
			Content string `json:"content"`
		} `json:"skills"`
	}
	if err := k8syaml.Unmarshal(chartRaw, &values); err != nil {
		t.Fatalf("parse chart values.yaml: %v", err)
	}
	if len(values.Skills) == 0 {
		t.Fatal("chart values.yaml has no skills")
	}
	for name, skill := range values.Skills {
		skills["chart skill "+name] = skill.Content
	}

	local, err := os.ReadFile(filepath.Join(repoRoot(t), "skills", "agenthive", "SKILL.md"))
	if err != nil {
		t.Fatalf("read local skill: %v", err)
	}
	skills["skills/agenthive/SKILL.md"] = string(local)

	if _, ok := skills["capability seed telegram"]; !ok {
		t.Fatal("telegram capability seed has no skill")
	}

	for source, content := range skills {
		for i, line := range strings.Split(content, "\n") {
			if match := claudeSkillPlaceholder.FindString(line); match != "" {
				t.Errorf("%s line %d contains %q, which Claude Code replaces with skill arguments; write ${N} instead: %s", source, i+1, match, strings.TrimSpace(line))
			}
		}
	}
}
