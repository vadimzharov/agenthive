package apiserver

import "testing"

func TestValidSessionName(t *testing.T) {
	for _, name := range []string{"agent", "tab-2", "1", "a-very-long-but-valid-session-name-123"} {
		if !validSessionName.MatchString(name) {
			t.Errorf("%q should be valid", name)
		}
	}
	for _, name := range []string{"", "Agent", "-tab", "tab_2", "tab/2", "tab-" + string(make([]byte, 32))} {
		if validSessionName.MatchString(name) {
			t.Errorf("%q should be invalid", name)
		}
	}
}
