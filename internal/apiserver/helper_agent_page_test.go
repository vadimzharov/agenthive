package apiserver

import (
	"strings"
	"testing"
)

func TestValidateAgentPageHelperFields(t *testing.T) {
	fields := []helperContextField{
		{Label: "Agent type", Value: "opencode"},
		{Label: "Mode", Value: "persistent"},
		{Label: "State", Value: "running"},
		{Label: "Open tab", Value: "network"},
		{Label: "Capabilities enabled", Value: `["browser","agenthive-access"]`},
		{Label: "Child agent", Value: "no"},
		{Label: "Network mode", Value: "restricted"},
		{Label: "Network presets", Value: `["internet-only"]`},
		{Label: "Edit available", Value: "yes"},
		{Label: "On hold after a restore", Value: "no"},
	}
	if err := validateAgentPageHelperFields(fields); err != nil {
		t.Fatalf("valid fields rejected: %v", err)
	}
	if err := validateAgentPageHelperFields([]helperContextField{{Label: "Agent type", Value: "team-agent"}}); err != nil {
		t.Fatalf("an agent type added by an admin was rejected: %v", err)
	}
	for _, tc := range []struct {
		name   string
		fields []helperContextField
	}{
		{"unknown field", append(append([]helperContextField{}, fields...), helperContextField{Label: "Agent name", Value: "private"})},
		{"agent type with other text", []helperContextField{{Label: "Agent type", Value: "team agent"}}},
		{"unknown state", []helperContextField{{Label: "State", Value: "running at example.invalid"}}},
		{"unlisted state", []helperContextField{{Label: "State", Value: "running at example.invalid"}}},
		{"invalid capability identifier", []helperContextField{{Label: "Capabilities enabled", Value: `["agent secret"]`}}},
		{"partial network", []helperContextField{{Label: "Network mode", Value: "open"}}},
		{"duplicate field", append(append([]helperContextField{}, fields[:1]...), fields[0])},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := validateAgentPageHelperFields(tc.fields); err == nil {
				t.Fatal("invalid fields were accepted")
			}
		})
	}
}

func TestValidateHelperQuestionRequestRejectsUnknownAgentPageField(t *testing.T) {
	request := helperQuestionRequest{
		Place: "agent/page", DocsPage: "/docs/use/agent-page/", Question: "help",
		Fields: []helperContextField{{Label: "Agent name", Value: "private"}},
	}
	if err := validateHelperQuestionRequest(request); err == nil {
		t.Fatal("unknown agent page field was accepted")
	}
}

func TestAgentPageHelperPromptContainsOnlyAllowlistedContext(t *testing.T) {
	fields := []helperContextField{
		{Label: "Agent type", Value: "opencode"},
		{Label: "Mode", Value: "persistent"},
		{Label: "State", Value: "running"},
		{Label: "Open tab", Value: "network"},
		{Label: "Capabilities enabled", Value: `["browser","agenthive-access"]`},
		{Label: "Child agent", Value: "no"},
		{Label: "Network mode", Value: "restricted"},
		{Label: "Network presets", Value: `["internet-only"]`},
		{Label: "Edit available", Value: "yes"},
		{Label: "On hold after a restore", Value: "no"},
	}
	request := helperQuestionRequest{Place: "agent/page", DocsPage: "/docs/use/agent-page/", Fields: fields, Question: "How do I give it internet access?"}
	if err := validateHelperQuestionRequest(request); err != nil {
		t.Fatalf("valid agent page request rejected: %v", err)
	}
	forbidden := request
	forbidden.Fields = append(append([]helperContextField(nil), fields...), helperContextField{Label: "Task instructions", Value: "TASK_INSTRUCTIONS_SECRET_MARKER"})
	if err := validateHelperQuestionRequest(forbidden); err == nil {
		t.Fatal("unallowlisted sensitive field was accepted")
	}
	prompt := buildHelperPrompt(helperPromptInput{Place: request.Place, DocsPage: request.DocsPage, Fields: request.Fields, Question: request.Question})
	if strings.Contains(prompt, "TASK_INSTRUCTIONS_SECRET_MARKER") || strings.Contains(prompt, "Agent name") {
		t.Fatal("prompt contains context outside the allowlisted fields")
	}
	for _, value := range []string{"opencode", "persistent", "running", "network", "agenthive-access", "restricted", "internet-only"} {
		if !strings.Contains(prompt, value) {
			t.Errorf("prompt omitted allowlisted context %q", value)
		}
	}
}

func TestAgentPageQuestionGetsTheEditAgentPage(t *testing.T) {
	s := &Server{docsDir: "../../docs"}
	docs := s.helperCapabilityDocsForQuestion(helperEditAgentDocs, "How do I add a skill to this agent?", "agent/page")
	if !strings.Contains(docs, "What you can change") || !strings.Contains(docs, "Restart pending") {
		t.Fatalf("the edit page isn't supplied: %q", docs)
	}
}
