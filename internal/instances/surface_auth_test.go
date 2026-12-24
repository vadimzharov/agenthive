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
