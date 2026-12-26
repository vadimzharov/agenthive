package instances

import (
	"encoding/json"
	"testing"
)

func TestAgentHiveProtectedSurfaces(t *testing.T) {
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
			got := hasAgentHiveProtectedSurface(spec, "terminal", "tty")
			if got != tc.want {
				t.Fatalf("protected = %v, want %v", got, tc.want)
			}
		})
	}
	brokenSibling := StoredSpec{Capabilities: map[string]json.RawMessage{
		"terminal": json.RawMessage(`{"tty":{"external":true,"host":"tty.example","auth":"agenthive"},"malformed-sibling":"not-an-object"}`),
	}}
	parts := AgentHiveProtectedSurfaces(brokenSibling)
	if len(parts) != 1 || parts[0].Capability != "terminal" || parts[0].Key != "tty" || !parts[0].External || parts[0].Host != "tty.example" {
		t.Fatalf("protected parts with malformed sibling = %#v", parts)
	}
}

func TestSurfacePartNamePreservesBuiltInsAndQualifiesExtensions(t *testing.T) {
	for _, tc := range []struct{ capability, key, want string }{
		{"terminal", "tty", "terminal"},
		{"browser", "web", "browser"},
		{"agent", "web-ui", "web-ui"},
		{"web-share", "web-ui", "surfaces:web-share:web-ui"},
		{"web-share", "share", "surfaces:web-share:share"},
	} {
		if got := SurfacePartName(tc.capability, tc.key); got != tc.want {
			t.Errorf("SurfacePartName(%q, %q) = %q, want %q", tc.capability, tc.key, got, tc.want)
		}
	}
}

func TestAgentMainHostRouteForSurfaceAuth(t *testing.T) {
	for _, tc := range []struct {
		name      string
		agentType AgentType
		want      bool
	}{
		{"opencode web UI remains directly routed", AgentOpenCode, true},
		{"protected opencode web UI is routed through AgentHive", AgentOpenCode, false},
		{"claude terminal is routed through AgentHive", AgentClaude, false},
		{"codex terminal is routed through AgentHive", AgentCodex, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			spec := StoredSpec{AgentType: tc.agentType, IngressHost: "surface.example", Capabilities: map[string]json.RawMessage{
				"terminal": json.RawMessage(`{"tty":{"external":true,"host":"surface.example","auth":"agenthive"}}`),
			}}
			if tc.name == "protected opencode web UI is routed through AgentHive" {
				spec.Capabilities = nil
				spec.IngressAuth = "agenthive"
			}
			values := map[string]interface{}{}
			newRouteValues(RoutingSettings{}).apply(values, "ingress", "httpRoute", spec.IngressHost, agentMainHostRouteEnabled(spec))
			ingress, _ := values["ingress"].(map[string]interface{})
			if got := ingress["enabled"] == true; got != tc.want {
				t.Fatalf("main host route enabled = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestProtectedOpencodeWebUIIsListedAsSurface(t *testing.T) {
	spec := StoredSpec{AgentType: AgentOpenCode, Mode: "persistent", IngressHost: "ui.example", IngressAuth: "agenthive"}
	parts := AgentHiveProtectedSurfaces(spec)
	if len(parts) != 1 || parts[0].Capability != "agent" || parts[0].Key != "web-ui" || parts[0].AgentType != string(AgentOpenCode) || !parts[0].External || parts[0].Host != spec.IngressHost {
		t.Fatalf("protected opencode URL = %+v", parts)
	}
	DefaultSurfaceAuthModes(&spec)
	if spec.IngressAuth != "agenthive" {
		t.Fatalf("explicit auth changed to %q", spec.IngressAuth)
	}
	spec.IngressAuth = ""
	DefaultSurfaceAuthModes(&spec)
	if spec.IngressAuth != "password" {
		t.Fatalf("default auth = %q, want password", spec.IngressAuth)
	}
}

func TestDefaultSurfaceAuthModesForAPIResponse(t *testing.T) {
	spec := StoredSpec{Capabilities: map[string]json.RawMessage{
		"terminal":  json.RawMessage(`{"tty":{"external":true,"host":"tty.example"}}`),
		"browser":   json.RawMessage(`{"web":{"external":true,"host":"browser.example","auth":"agenthive"}}`),
		"web-share": json.RawMessage(`{"share":{"external":true,"host":"share.example"}}`),
	}}
	DefaultSurfaceAuthModes(&spec)
	var terminal map[string]json.RawMessage
	var tty map[string]json.RawMessage
	_ = json.Unmarshal(spec.Capabilities["terminal"], &terminal)
	_ = json.Unmarshal(terminal["tty"], &tty)
	var auth string
	_ = json.Unmarshal(tty["auth"], &auth)
	if auth != "password" {
		t.Fatalf("omitted auth response mode = %q, want password", auth)
	}
	if !hasAgentHiveProtectedSurface(spec, "browser", "web") {
		t.Fatal("explicit AgentHive sign-in mode changed in API response")
	}
	var extension map[string]json.RawMessage
	var share map[string]json.RawMessage
	_ = json.Unmarshal(spec.Capabilities["web-share"], &extension)
	_ = json.Unmarshal(extension["share"], &share)
	_ = json.Unmarshal(share["auth"], &auth)
	if auth != "password" {
		t.Fatalf("extension omitted auth response mode = %q, want password", auth)
	}
}
