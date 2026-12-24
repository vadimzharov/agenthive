package instances

import (
	"encoding/json"
	"testing"
)

func TestSurfaceUsesAgentHiveAuth(t *testing.T) {
	for _, tc := range []struct {
		name, raw string
		want      bool
	}{
		{"protected terminal", `{"tty":{"external":true,"host":"tty.example","auth":"agenthive"}}`, true},
		{"password terminal", `{"tty":{"external":true,"host":"tty.example"}}`, false},
		{"other part", `{"web":{"external":true,"auth":"agenthive"}}`, false},
		{"malformed", `{`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			spec := StoredSpec{Capabilities: map[string]json.RawMessage{"terminal": json.RawMessage(tc.raw)}}
			if got := surfaceUsesAgentHiveAuth(spec, "terminal", "tty"); got != tc.want {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestAgentMainHostRouteForSurfaceAuth(t *testing.T) {
	for _, tc := range []struct {
		name      string
		agentType AgentType
		want      bool
	}{
		{"opencode web UI remains directly routed", AgentOpenCode, true},
		{"claude terminal is routed through AgentHive", AgentClaude, false},
		{"codex terminal is routed through AgentHive", AgentCodex, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			spec := StoredSpec{AgentType: tc.agentType, IngressHost: "surface.example", Capabilities: map[string]json.RawMessage{
				"terminal": json.RawMessage(`{"tty":{"external":true,"host":"surface.example","auth":"agenthive"}}`),
			}}
			values := map[string]interface{}{}
			newRouteValues(RoutingSettings{}).apply(values, "ingress", "httpRoute", spec.IngressHost, agentMainHostRouteEnabled(spec))
			ingress, _ := values["ingress"].(map[string]interface{})
			if got := ingress["enabled"] == true; got != tc.want {
				t.Fatalf("main host route enabled = %v, want %v", got, tc.want)
			}
		})
	}
}
