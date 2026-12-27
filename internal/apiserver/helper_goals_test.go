package apiserver

import (
	"strings"
	"testing"
)

func TestHelperCapabilityGoalsSection(t *testing.T) {
	markdown := "# Index\n\nIntro\n\n## I want an agent that…\n\n| Goal | Capability | Page |\n|---|---|---|\n| delegates work | AgentHive access | [Access](agenthive-access.md) |\n\n## Custom capabilities\n\nLater text.\n"
	section := helperCapabilityGoalsSection(markdown)
	if !strings.Contains(section, "delegates work") || strings.Contains(section, "Later text") {
		t.Fatalf("goals section = %q", section)
	}
	if helperCapabilityGoalsSection("# Missing\n\nNo mapping.\n") != "" {
		t.Fatal("missing goal section should be empty")
	}
}

func TestBuildHelperPromptIncludesCapabilityGuideOnlyForAgentAndTemplatePlaces(t *testing.T) {
	for _, place := range []string{"agent/page", "new-agent/agent", "edit-agent/capabilities", "template/parameters"} {
		prompt := buildHelperPrompt(helperPromptInput{Place: place, CapabilityGoals: "I want an agent that delegates → AgentHive access."})
		if !strings.Contains(prompt, "AgentHive access") {
			t.Errorf("%s prompt did not include capability guide", place)
		}
	}
	for _, place := range []string{"harness/list", "agents/list"} {
		prompt := buildHelperPrompt(helperPromptInput{Place: place, CapabilityGoals: "private guide marker"})
		if strings.Contains(prompt, "private guide marker") {
			t.Errorf("%s prompt included capability guide", place)
		}
	}
}

func TestBuildAgentPageHelperPromptGivesPageSpecificSteps(t *testing.T) {
	prompt := buildHelperPrompt(helperPromptInput{Place: "agent/page"})
	for _, rule := range []string{
		"name the tab or control in the UI",
		"Capability changes usually need a restart",
		"network preset changes apply right away",
		"resolve the hold before suggesting edits",
	} {
		if !strings.Contains(prompt, rule) {
			t.Errorf("agent page prompt is missing %q", rule)
		}
	}
}
