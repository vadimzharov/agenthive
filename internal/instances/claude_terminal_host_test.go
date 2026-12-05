package instances

import (
	"encoding/json"
	"testing"
)

func TestClaudeTerminalHostAndReportedURL(t *testing.T) {
	const defaultHost = "generated.example.test"
	tests := []struct {
		name        string
		capability  string
		requestHost *string
		update      bool
		wantHost    string
	}{
		{name: "external without host gets default", capability: `{"tty":{"external":true}}`, wantHost: defaultHost},
		{name: "explicit terminal host", capability: `{"tty":{"external":true,"host":"tty.example.test"}}`, wantHost: "tty.example.test"},
		{name: "ingress update synchronizes existing terminal host", capability: `{"tty":{"external":true,"host":"old.example.test"}}`, requestHost: strp("new.example.test"), update: true, wantHost: "new.example.test"},
		{name: "external false clears host", capability: `{"tty":{"external":false}}`, wantHost: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			caps := map[string]json.RawMessage{"terminal": json.RawMessage(`{"tty":` + tt.capability + `}`)}
			ingress := tt.requestHost
			if tt.update {
				stored := StoredSpec{AgentType: AgentClaude, IngressHost: "old.example.test", Capabilities: map[string]json.RawMessage{
					"terminal": json.RawMessage(`{"tty":{"external":true,"host":"old.example.test"}}`),
				}}
				applyUpdateHosts(&stored, UpdateRequest{IngressHost: tt.requestHost})
				ingress = &stored.IngressHost
				caps = stored.Capabilities
			}
			wantDefault, err := syncTerminalTTYIngressHost(AgentClaude, &ingress, caps, nil)
			if err != nil {
				t.Fatal(err)
			}
			if wantDefault {
				defaulted := defaultHost
				ingress = &defaulted
				var terminal map[string]json.RawMessage
				var tty map[string]json.RawMessage
				_ = json.Unmarshal(caps["terminal"], &terminal)
				_ = json.Unmarshal(terminal["tty"], &tty)
				tty["host"], _ = json.Marshal(defaultHost)
				terminal["tty"], _ = json.Marshal(tty)
				caps["terminal"], _ = json.Marshal(terminal)
			}
			if ingress != nil && *ingress != tt.wantHost {
				t.Fatalf("ingressHost = %q, want %q", *ingress, tt.wantHost)
			}
			var terminal map[string]json.RawMessage
			var tty map[string]json.RawMessage
			_ = json.Unmarshal(caps["terminal"], &terminal)
			_ = json.Unmarshal(terminal["tty"], &tty)
			var mapHost string
			_ = json.Unmarshal(tty["host"], &mapHost)
			if mapHost != tt.wantHost {
				t.Fatalf("terminal.tty.host = %q, want %q", mapHost, tt.wantHost)
			}
			var reportedURL string
			if *ingress != "" {
				reportedURL = "https://" + *ingress
			}
			wantURL := ""
			if tt.wantHost != "" {
				wantURL = "https://" + tt.wantHost
			}
			if reportedURL != wantURL {
				t.Fatalf("reported URL = %q, want %q", reportedURL, wantURL)
			}
		})
	}
}
