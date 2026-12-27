package apiserver

import "testing"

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
	for _, tc := range []struct {
		name   string
		fields []helperContextField
	}{
		{"unknown field", append(append([]helperContextField{}, fields...), helperContextField{Label: "Agent name", Value: "private"})},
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
