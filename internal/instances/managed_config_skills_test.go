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
		// opencode's skill spec: frontmatter name matches the folder name
		// (the skills.<key> the chart mounts it under).
		if !strings.HasPrefix(content, "---\nname: "+name+"\n") || !strings.Contains(content, "\ndescription: ") {
			t.Errorf("skills.%s frontmatter must start with name: %s and have a description:\n%.200s", name, name, content)
		}
	}
	uploads := defaults[uploadsSkill]
	for _, required := range []string{"uploaded", "attached", "dropped", "pasted", "$AGENTHIVE_UPLOADS_DIR", "ls -t \"$AGENTHIVE_UPLOADS_DIR\" | head", "Do not", "commit uploaded files"} {
		if !strings.Contains(strings.ToLower(uploads), strings.ToLower(required)) {
			t.Errorf("uploads skill missing %q", required)
		}
	}
}

func TestIsBuiltinSkillName(t *testing.T) {
	for name, want := range map[string]bool{
		opencodeConfigSkill: true,
		codexConfigSkill:    true,
		agentFilesSkill:     true,
		uploadsSkill:        true,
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
	if err := validateCustomSkill(uploadsSkill, "d", "b"); err == nil {
		t.Errorf("custom skill named %q was accepted", uploadsSkill)
	}
	if err := validateCustomSkill(agentFilesSkill, "d", "b"); err == nil {
		t.Errorf("custom skill named %q was accepted", agentFilesSkill)
	}
}

func TestAgentFilesAreFingerprintInput(t *testing.T) {
	base := StoredSpec{AgentType: AgentOpenCode, Mode: "persistent"}
	changed := base
	changed.OpencodeConfigJSON = `{"theme":"dark"}`
	if hashBuiltinSkills(base, nil) == hashBuiltinSkills(changed, nil) {
		t.Fatal("agent file content change did not change the built-in file hash")
	}
}

func TestUploadsContentIsFingerprintInput(t *testing.T) {
	spec := StoredSpec{AgentType: AgentOpenCode, Mode: "persistent"}
	base := map[string]HarnessSkill{uploadsSkill: {Content: "original"}}
	changed := map[string]HarnessSkill{uploadsSkill: {Content: "changed"}}
	if hashBuiltinSkills(spec, base) == hashBuiltinSkills(spec, changed) {
		t.Fatal("uploads content change did not change the built-in skill hash")
	}
}
