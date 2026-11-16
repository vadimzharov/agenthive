package instances

import (
	"strings"
	"testing"
)

// The managed-config skills (issue #67) are looked up by these constants
// in buildValues; a rename on either side would silently mount an empty
// SKILL.md.
func TestManagedConfigSkillsExistInChart(t *testing.T) {
	defaults, err := defaultSkillContent()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{opencodeConfigSkill, codexConfigSkill} {
		content, ok := defaults[name]
		if !ok {
			t.Errorf("chart values.yaml has no skills.%s", name)
			continue
		}
		if !strings.HasPrefix(content, "---\nname: ") || !strings.Contains(content, "\ndescription: ") {
			t.Errorf("skills.%s content lacks name/description frontmatter:\n%.200s", name, content)
		}
	}
}

func TestIsBuiltinSkillName(t *testing.T) {
	for name, want := range map[string]bool{
		opencodeConfigSkill: true,
		codexConfigSkill:    true,
		"buildkitd":         true,
		"my-skill":          false,
	} {
		if got := isBuiltinSkillName(name); got != want {
			t.Errorf("isBuiltinSkillName(%q) = %v, want %v", name, got, want)
		}
	}
	if err := validateCustomSkill(opencodeConfigSkill, "d", "b"); err == nil {
		t.Errorf("custom skill named %q was accepted", opencodeConfigSkill)
	}
}
