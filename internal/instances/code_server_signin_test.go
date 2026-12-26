package instances

import "testing"

func TestCodeServerImageSupportsSignIn(t *testing.T) {
	tests := []struct {
		image string
		want  bool
	}{
		{`{"repository":"ghcr.io/vadimzharov/agenthive-code-server","tag":"v0.1.2"}`, false},
		{`{"repository":"registry.example/team/agenthive-code-server","tag":"v0.1.3"}`, true},
		{`{"repository":"registry.example/team/agenthive-code-server","tag":"sha-abcd"}`, true},
		{`{"repository":"registry.example/team/custom-code-server","tag":"v0.2.0"}`, false},
		{`{}`, false},
	}
	for _, tc := range tests {
		if got := CodeServerImageSupportsSignIn(tc.image); got != tc.want {
			t.Errorf("CodeServerImageSupportsSignIn(%s) = %v, want %v", tc.image, got, tc.want)
		}
	}
}
